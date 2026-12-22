package http

import (
	"log/slog"

	"maragu.dev/glue/http"

	"app/service"
)

func InjectHTTPRouter(log *slog.Logger, svc *service.Fat, client oauthClient) func(*Router) {
	return func(r *Router) {
		OAuthDocuments(r, client)

		r.Group(func(r *http.Router) {
			r.Use(redactCallbackQuery, AddUserToContext(log, svc, r.SM))

			r.Group(func(r *http.Router) {
				Home(r, log)
				Login(r, svc, r.SM, client)
			})
		})
	}
}

// InjectHTTPLogout adds the route for signing out, which isn't behind the middleware of the other routes.
func InjectHTTPLogout(svc *service.Fat, client oauthClient) func(*Router) {
	return func(r *Router) {
		Logout(r, svc, r.SM, client)
	}
}
