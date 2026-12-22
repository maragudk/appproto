package http

import (
	"context"
	"crypto/rand"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"unicode"

	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
	gluehttp "maragu.dev/glue/http"
	. "maragu.dev/gomponents"

	"app/html"
	"app/model"
)

type loginer interface {
	StartLogin(ctx context.Context, identifier, browserID, redirect string) (string, error)
	CompleteLogin(ctx context.Context, callback model.OAuthCallback, browserID string) (model.Login, error)
	Logout(ctx context.Context, userID model.UserID, id model.OAuthSessionID) error
}

type loginSessionManager interface {
	GetString(ctx context.Context, key string) string
	Put(ctx context.Context, key string, val any)
	Remove(ctx context.Context, key string)
	RenewToken(ctx context.Context) error
}

// Login page, and the OAuth flow that it starts, which ends at the callback.
func Login(r *Router, svc loginer, sm loginSessionManager, client oauthClient) {
	// The cookie session key for the random value that ties logins to the browser they started in.
	const browserIDKey = "oauthBrowserID"

	r.Group(func(r *Router) {
		r.Use(addClientTypeToSpan(client))
		if !client.Confidential() {
			r.Use(redirectToLoopbackAddress)
		}

		r.Get("/login", func(props html.PageProps) (Node, error) {
			redirect := localPath(props.R.FormValue("redirect"))
			if props.UserID != nil {
				http.Redirect(props.W, props.R, redirect, http.StatusSeeOther)
				return nil, nil
			}

			return html.LoginPage(html.LoginPageProps{PageProps: props, Redirect: redirect}), nil
		})

		r.Post("/login", func(props html.PageProps) (Node, error) {
			redirect := localPath(props.R.FormValue("redirect"))
			if props.UserID != nil {
				http.Redirect(props.W, props.R, redirect, http.StatusSeeOther)
				return nil, nil
			}

			// Logins in several tabs share the browser ID, so that each of them can complete.
			browserID := sm.GetString(props.Ctx, browserIDKey)
			if browserID == "" {
				browserID = rand.Text()
			}

			handle := props.R.FormValue("handle")
			redirectURL, err := svc.StartLogin(props.Ctx, trimHandle(handle), browserID, redirect)
			if err != nil {
				loginProps := html.LoginPageProps{PageProps: props, Handle: handle, Redirect: redirect}
				switch {
				case errors.Is(err, model.ErrorAccountNotFound):
					loginProps.Error = "We couldn’t find that account. Check the handle, and try again."
					return html.LoginPage(loginProps), gluehttp.Error{Code: http.StatusBadRequest, Err: err}
				case errors.Is(err, model.ErrorAuthServerUnavailable):
					loginProps.Error = "We couldn’t reach the server that your account is on. Try again in a little while."
					return html.LoginPage(loginProps), gluehttp.Error{Code: http.StatusBadGateway, Err: err}
				default:
					return html.ErrorPage(props), err
				}
			}

			sm.Put(props.Ctx, browserIDKey, browserID)
			http.Redirect(props.W, props.R, redirectURL, http.StatusSeeOther)
			return nil, nil
		})

		r.Get("/oauth/callback", func(props html.PageProps) (Node, error) {
			// Someone who is already signed in, for example in another tab, stays signed in as who they are.
			if props.UserID != nil {
				http.Redirect(props.W, props.R, "/", http.StatusSeeOther)
				return nil, nil
			}

			query := props.R.URL.Query()
			login, err := svc.CompleteLogin(props.Ctx, model.OAuthCallback{
				State:  query.Get("state"),
				Issuer: query.Get("iss"),
				Code:   query.Get("code"),
				Error:  query.Get("error"),
			}, sm.GetString(props.Ctx, browserIDKey))
			if err != nil {
				return loginFailedPage(props, err)
			}

			// A new token makes sure that nobody else can know the token of the signed-in session. Only do it now,
			// because the old token stops working at once, and logins in other tabs need it until then.
			if err := sm.RenewToken(props.Ctx); err != nil {
				span := trace.SpanFromContext(props.Ctx)
				span.RecordError(err)
				if err := svc.Logout(props.Ctx, login.UserID, login.SessionID); err != nil {
					span.RecordError(err)
				}
				return html.ErrorPage(props), err
			}

			sm.Remove(props.Ctx, browserIDKey)
			sm.Put(props.Ctx, gluehttp.SessionUserIDKey, string(login.UserID))
			sm.Put(props.Ctx, SessionOAuthSessionIDKey, string(login.SessionID))
			http.Redirect(props.W, props.R, localPath(login.Redirect), http.StatusSeeOther)
			return nil, nil
		})
	})
}

func loginFailedPage(props html.PageProps, err error) (Node, error) {
	var message string
	var code int
	switch {
	case errors.Is(err, model.ErrorLoginDenied):
		message, code = "You declined to sign in, so nothing has been shared with us.", http.StatusForbidden
	case errors.Is(err, model.ErrorOAuthRequestNotFound):
		message, code = "This sign-in has expired or was already used.", http.StatusBadRequest
	case errors.Is(err, model.ErrorOAuthRequestOtherBrowser):
		message, code = "This sign-in was started in another browser, or your cookies were cleared since.", http.StatusBadRequest
	case errors.Is(err, model.ErrorIssuerMismatch):
		message, code = "The answer to this sign-in came from the wrong server, so we stopped it.", http.StatusBadRequest
	case errors.Is(err, model.ErrorTokenExchange):
		message, code = "The server that your account is on didn’t complete the sign-in.", http.StatusBadGateway
	case errors.Is(err, model.ErrorScopeNotGranted):
		message, code = "We didn’t get the permissions that we need to sign you in.", http.StatusForbidden
	case errors.Is(err, model.ErrorUserInactive):
		message, code = "Your account has been deactivated here, so you can’t sign in.", http.StatusForbidden
	default:
		return html.ErrorPage(props), err
	}
	return html.LoginFailedPage(html.LoginFailedPageProps{PageProps: props, Message: message}), gluehttp.Error{Code: code, Err: err}
}

type logouter interface {
	Logout(ctx context.Context, userID model.UserID, id model.OAuthSessionID) error
}

// Logout ends the user's OAuth session and cookie session in this browser.
func Logout(r *Router, svc logouter, sm sessionGetterDestroyer, client oauthClient) {
	r.Group(func(r *Router) {
		r.Use(addClientTypeToSpan(client))

		r.Post("/logout", func(props html.PageProps) (Node, error) {
			if props.UserID != nil {
				id := model.OAuthSessionID(sm.GetString(props.Ctx, SessionOAuthSessionIDKey))
				if err := svc.Logout(props.Ctx, *props.UserID, id); err != nil {
					// The cookie session is what keeps the user signed in here, so carry on with that.
					trace.SpanFromContext(props.Ctx).RecordError(err)
				}

				if err := sm.Destroy(props.Ctx); err != nil {
					trace.SpanFromContext(props.Ctx).RecordError(err)
					return html.ErrorPage(props), err
				}
			}

			http.Redirect(props.W, props.R, "/", http.StatusSeeOther)
			return nil, nil
		})
	})
}

func addClientTypeToSpan(client oauthClient) gluehttp.Middleware {
	clientType := "localhost"
	if client.Confidential() {
		clientType = "confidential"
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			trace.SpanFromContext(r.Context()).SetAttributes(attribute.String("oauth.client_type", clientType))
			next.ServeHTTP(w, r)
		})
	}
}

// redactCallbackQuery is [gluehttp.Middleware] that keeps the authorization code and the state out of the request's
// span, which [gluehttp.OpenTelemetry] has already put the whole query on.
func redactCallbackQuery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth/callback" && r.URL.RawQuery != "" {
			trace.SpanFromContext(r.Context()).SetAttributes(semconv.URLQuery("REDACTED"))
		}
		next.ServeHTTP(w, r)
	})
}

// redirectToLoopbackAddress is [gluehttp.Middleware] that sends browsers from localhost to 127.0.0.1, which is where
// authorization servers send them back to for a localhost client. Cookies from one don't go to the other, so a login
// that starts on localhost can't complete.
func redirectToLoopbackAddress(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, port, err := net.SplitHostPort(r.Host)
		if err != nil {
			host, port = r.Host, ""
		}
		if !strings.EqualFold(host, "localhost") {
			next.ServeHTTP(w, r)
			return
		}

		u := url.URL{Scheme: "http", Host: "127.0.0.1", Path: r.URL.Path, RawQuery: r.URL.RawQuery}
		if port != "" {
			u.Host = net.JoinHostPort(u.Host, port)
		}
		// See Other makes the browser use GET, also for a form.
		http.Redirect(w, r, u.String(), http.StatusSeeOther)
	})
}

// trimHandle of what comes along when people paste one: an @, and space and invisible characters around it.
func trimHandle(handle string) string {
	invisible := func(r rune) bool {
		return unicode.IsSpace(r) || unicode.Is(unicode.Cf, r)
	}
	return strings.TrimFunc(strings.TrimPrefix(strings.TrimFunc(handle, invisible), "@"), invisible)
}

// localPath is the given path and query if it's on this site, and otherwise "/", so that a link to the app can't send
// users on to another site.
func localPath(path string) string {
	// Browsers read a backslash as a slash, and drop tabs and newlines, so any of them can hide a "//".
	unsafe := func(r rune) bool {
		return r == '\\' || unicode.IsControl(r)
	}
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.ContainsFunc(path, unsafe) {
		return "/"
	}
	u, err := url.Parse(path)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil {
		return "/"
	}
	return path
}
