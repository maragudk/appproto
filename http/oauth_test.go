package http_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"maragu.dev/is"
)

func TestOAuthDocuments(t *testing.T) {
	t.Run("don't exist for a localhost client", func(t *testing.T) {
		a := newApp(t, nil)

		for _, path := range []string{"/oauth-client-metadata.json", "/oauth/jwks.json"} {
			res, _ := a.get(t, path)
			is.Equal(t, http.StatusNotFound, res.StatusCode, path)
		}
	})

	t.Run("are JSON for a confidential client, and hold no private key", func(t *testing.T) {
		a := newApp(t, nil, confidential)

		res, body := a.get(t, "/oauth-client-metadata.json")
		is.Equal(t, http.StatusOK, res.StatusCode)
		is.Equal(t, "application/json", res.Header.Get("Content-Type"))
		var metadata map[string]any
		is.NotError(t, json.Unmarshal([]byte(body), &metadata))
		is.Equal(t, any(confidential+"/oauth-client-metadata.json"), metadata["client_id"])
		is.Equal(t, any(confidential+"/oauth/jwks.json"), metadata["jwks_uri"])
		is.Equal(t, any("atproto"), metadata["scope"])
		is.Equal(t, any("private_key_jwt"), metadata["token_endpoint_auth_method"])
		is.Equal(t, any(true), metadata["dpop_bound_access_tokens"])
		is.Equal(t, any("Glitter"), metadata["client_name"])

		res, body = a.get(t, "/oauth/jwks.json")
		is.Equal(t, http.StatusOK, res.StatusCode)
		is.Equal(t, "application/json", res.Header.Get("Content-Type"))
		is.True(t, strings.Contains(body, `"x":`) && strings.Contains(body, `"y":`), body)
		is.True(t, !strings.Contains(body, `"d":`), body)
	})
}
