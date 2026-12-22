package model

import (
	"context"

	"maragu.dev/glue/model"
)

type UserID = model.UserID

type User struct {
	// ID is the user's DID, such as "did:plc:..." or "did:web:...". It is the user's permanent identity on atproto,
	// unlike the handle, which is a mutable display value that must never be used as a key.
	ID      UserID
	Created Time
	Updated Time
	// Handle is the user's last verified handle, cached for display. It is nil when the user has no verified handle.
	// Handles are not unique: a stale cached handle can match another user's current one.
	Handle *string
	// Active is false when the app has deactivated the user.
	Active bool
}

type contextKey string

const contextUserKey = contextKey("user")

// ContextWithUser is the context with the given signed-in user in it.
func ContextWithUser(ctx context.Context, u User) context.Context {
	return context.WithValue(ctx, contextUserKey, &u)
}

// UserFromContext is the signed-in user, or nil if there is none.
func UserFromContext(ctx context.Context) *User {
	u, _ := ctx.Value(contextUserKey).(*User)
	return u
}

type Role = model.Role

const (
	RoleAdmin Role = "admin"
)

type Permission = model.Permission
