// Package service provides business logic.
// See https://www.alexedwards.net/blog/the-fat-service-pattern
package service

import (
	"context"
	"log/slog"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"

	"app/atproto"
	"app/model"
	"app/sqlite"
)

// Fat holds the business logic, one exported method per operation.
//
// It carries only what every operation needs: the logger and the tracer. Capabilities belong to each
// operation's wiring function ([GetUser]), which sets that operation's func field from what it is
// given — so an operation cannot reach a capability it did not declare, since Fat holds none itself,
// and a method panics if never wired.
//
// The func fields are written once by the wiring functions and only read after that, so a wired Fat
// is safe for concurrent use. Wiring an operation that is already wired panics.
type Fat struct {
	log    *slog.Logger
	tracer trace.Tracer

	completeLogin      func(ctx context.Context, callback model.OAuthCallback, browserID string) (model.Login, error)
	deleteStaleOAuth   func(ctx context.Context) error
	getUser            func(ctx context.Context, id model.UserID) (model.User, error)
	logout             func(ctx context.Context, userID model.UserID, id model.OAuthSessionID) error
	oauthSessionExists func(ctx context.Context, userID model.UserID, id model.OAuthSessionID) (bool, error)
	startLogin         func(ctx context.Context, identifier, browserID, redirect string) (string, error)
}

// NewFatOptions is the configuration a [Fat] carries whatever it ends up wired to. The capabilities
// belong to the wiring functions, and the tracer is the package's own.
type NewFatOptions struct {
	Log *slog.Logger
}

// NewFat with no operation wired: the wiring functions wire one operation each, [Setup] all of them
// at once. A nil Log discards.
func NewFat(opts NewFatOptions) *Fat {
	if opts.Log == nil {
		opts.Log = slog.New(slog.DiscardHandler)
	}

	return &Fat{
		log:    opts.Log,
		tracer: otel.Tracer("app/service"),
	}
}

// Setup every operation of the given [Fat] with the real capabilities, named concretely: the narrow
// interfaces exist for the operations rather than for this.
//
// The wiring functions it calls are the list of what each operation actually depends on. A new
// capability becomes a parameter here even before any operation wires it, so the first operation to
// need it finds it already plumbed.
func Setup(f *Fat, db *sqlite.Database, client *atproto.Client) {
	CompleteLogin(f, db, client)
	DeleteStaleOAuth(f, db, client)
	GetUser(f, db)
	Logout(f, client)
	OAuthSessionExists(f, db)
	StartLogin(f, db, client)
}

// userGetter is the store a user is read from.
type userGetter interface {
	GetUser(ctx context.Context, id model.UserID) (model.User, error)
}

// GetUser wires [Fat.GetUser] to the given store.
//
// Panics if the operation is already wired, since that is a composition mistake rather than a way to
// swap a store out from under a running operation.
func GetUser(f *Fat, db userGetter) {
	if f.getUser != nil {
		panic("service: GetUser already wired")
	}

	f.getUser = db.GetUser
}

// GetUser with the given ID.
//
// Panics unless the operation was wired, by [Setup] or by the function of the same name.
func (f *Fat) GetUser(ctx context.Context, id model.UserID) (model.User, error) {
	if f.getUser == nil {
		panic("service: GetUser not wired; call service.GetUser or service.Setup")
	}

	return f.getUser(ctx, id)
}
