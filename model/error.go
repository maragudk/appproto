package model

import "maragu.dev/glue/model"

const (
	ErrorUserInactive = model.ErrorUserInactive
	ErrorUserNotFound = model.ErrorUserNotFound
)

const (
	// ErrorAccountNotFound when what a user signs in with isn't an account or server that exists.
	ErrorAccountNotFound = Error("account not found")
	// ErrorAuthServerUnavailable when a user's account, PDS, or authorization server can't be reached or used.
	ErrorAuthServerUnavailable = Error("authorization server unavailable")
	// ErrorIssuerMismatch when a callback comes from another authorization server than the user was sent to.
	ErrorIssuerMismatch = Error("issuer mismatch")
	// ErrorLoginDenied when the user declines to sign in at their authorization server.
	ErrorLoginDenied = Error("login denied")
	// ErrorOAuthRequestNotFound when there is no pending sign-in for a state, because it's unknown, old, or used.
	ErrorOAuthRequestNotFound = Error("oauth request not found")
	// ErrorOAuthRequestOtherBrowser when a pending sign-in was started in another browser.
	ErrorOAuthRequestOtherBrowser = Error("oauth request from other browser")
	// ErrorOAuthSessionNotFound when a user has no such OAuth session, or it has ended.
	ErrorOAuthSessionNotFound = Error("oauth session not found")
	// ErrorScopeNotGranted when the user didn't grant the app the scopes it needs.
	ErrorScopeNotGranted = Error("scope not granted")
	// ErrorTokenExchange when the authorization server doesn't give the app valid tokens for the user.
	ErrorTokenExchange = Error("token exchange failed")
)
