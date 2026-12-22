package model

// OAuthSessionID tells a user's OAuth sessions apart, one for each browser they are signed in with.
// It is a lookup key and not a credential.
type OAuthSessionID string

// OAuthRequest is a pending sign-in: what has to be remembered from when a user is sent to their authorization server
// until they come back. Except for the URLs, all of it is secret.
type OAuthRequest struct {
	// State is the random value that identifies the request, and that the authorization server sends back.
	State   string
	Created Time
	Updated Time
	// BrowserID is a random value that is also in the cookie session of the browser that started the sign-in, so that
	// no other browser can complete it.
	BrowserID string `db:"browser_id"`
	// Redirect is the local path to send the user to after signing in.
	Redirect string
	// AccountDID that the sign-in was started for. It is nil if it was started with a server instead of an account.
	AccountDID          *UserID `db:"account_did"`
	AuthServerURL       string  `db:"auth_server_url"`
	TokenEndpoint       string  `db:"token_endpoint"`
	RevocationEndpoint  string  `db:"revocation_endpoint"`
	RequestURI          string  `db:"request_uri"`
	Scopes              string
	PKCEVerifier        string `db:"pkce_verifier"`
	AuthServerDPoPNonce string `db:"auth_server_dpop_nonce"`
	DPoPPrivateKey      string `db:"dpop_private_key"`
}

// OAuthSession of a user in one browser, with the tokens for the user's PDS.
type OAuthSession struct {
	UserID  UserID `db:"user_id"`
	ID      OAuthSessionID
	Created Time
	Updated Time
	// Refreshed is when the current tokens were issued.
	Refreshed     Time
	PDSURL        string `db:"pds_url"`
	AuthServerURL string `db:"auth_server_url"`
	TokenEndpoint string `db:"token_endpoint"`
	// RevocationEndpoint is empty if the authorization server doesn't have one.
	RevocationEndpoint string `db:"revocation_endpoint"`
	// Scopes that the user granted, separated by spaces.
	Scopes              string
	AccessToken         string `db:"access_token"`
	RefreshToken        string `db:"refresh_token"`
	AuthServerDPoPNonce string `db:"auth_server_dpop_nonce"`
	PDSDPoPNonce        string `db:"pds_dpop_nonce"`
	DPoPPrivateKey      string `db:"dpop_private_key"`
}

// OAuthCallback is what the authorization server sends back with the user's browser.
type OAuthCallback struct {
	State  string
	Issuer string
	// Code to exchange for tokens. It is empty if there is an Error.
	Code string
	// Error is the OAuth error code, such as "access_denied". It is empty if the user signed in.
	Error string
}

// Login is a completed sign-in.
type Login struct {
	UserID    UserID
	SessionID OAuthSessionID
	// Redirect is the local path to send the user to.
	Redirect string
}
