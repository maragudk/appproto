package http

import (
	"encoding/json"
	"net/http"

	"go.opentelemetry.io/otel/trace"
)

type oauthClient interface {
	Confidential() bool
	ClientMetadata() any
	JWKS() any
}

// OAuthDocuments that describe the app to authorization servers, which fetch them without a session. They don't exist
// for a localhost client, which authorization servers already know what to think of.
func OAuthDocuments(r *Router, client oauthClient) {
	if !client.Confidential() {
		return
	}

	r.Mux.Get("/oauth-client-metadata.json", jsonHandler(client.ClientMetadata()))
	r.Mux.Get("/oauth/jwks.json", jsonHandler(client.JWKS()))
}

func jsonHandler(v any) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(v); err != nil {
			trace.SpanFromContext(r.Context()).RecordError(err)
		}
	}
}
