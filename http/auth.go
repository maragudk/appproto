package http

import (
	"context"
	"log/slog"
	"net/http"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	gluehttp "maragu.dev/glue/http"

	"app/model"
)

// SessionOAuthSessionIDKey is the cookie session key for the ID of the user's OAuth session, next to
// [gluehttp.SessionUserIDKey] for the user's ID.
const SessionOAuthSessionIDKey = "oauthSessionID"

type userGetter interface {
	GetUser(ctx context.Context, id model.UserID) (model.User, error)
	OAuthSessionExists(ctx context.Context, userID model.UserID, id model.OAuthSessionID) (bool, error)
}

type sessionGetterDestroyer interface {
	Destroy(ctx context.Context) error
	GetString(ctx context.Context, key string) string
}

// AddUserToContext is [gluehttp.Middleware] to add an authenticated user to the request context, if the user ID is available in the request context.
//
// A user whose OAuth session is gone is signed out instead: the cookie session is destroyed, and the browser is asked to
// load the page again without it.
func AddUserToContext(log *slog.Logger, ug userGetter, sm sessionGetterDestroyer) gluehttp.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()

			userID := gluehttp.GetUserIDFromContext(ctx)
			if userID == nil {
				next.ServeHTTP(w, r)
				return
			}

			sessionID := model.OAuthSessionID(sm.GetString(ctx, SessionOAuthSessionIDKey))
			exists, err := ug.OAuthSessionExists(ctx, *userID, sessionID)
			if err != nil {
				log.Error("Error checking OAuth session", "error", err)
				http.Error(w, "error checking session", http.StatusBadGateway)
				return
			}
			if !exists {
				trace.SpanFromContext(ctx).SetAttributes(attribute.Bool("oauth.session_missing", true))
				if err := sm.Destroy(ctx); err != nil {
					log.Error("Error destroying session without OAuth session", "error", err)
					http.Error(w, "error destroying session", http.StatusBadGateway)
					return
				}
				location := "/login"
				if r.Method == http.MethodGet || r.Method == http.MethodHead {
					location = localPath(r.URL.RequestURI())
				}
				http.Redirect(w, r, location, http.StatusSeeOther)
				return
			}

			user, err := ug.GetUser(ctx, *userID)
			if err != nil {
				log.Error("Error getting user from context", "error", err)
				http.Error(w, "error getting user from context", http.StatusBadGateway)
				return
			}

			next.ServeHTTP(w, r.WithContext(model.ContextWithUser(ctx, user)))
		})
	}
}
