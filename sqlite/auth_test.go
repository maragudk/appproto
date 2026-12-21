package sqlite_test

import (
	"slices"
	"strings"
	"testing"

	"maragu.dev/is"

	"app/model"
	"app/sqlitetest"
)

const adminID = model.UserID("did:plc:qwertyuiopasdfghjklzxcvb")

func TestUsersTable(t *testing.T) {
	t.Run("rejects an id that is not a DID", func(t *testing.T) {
		tests := []struct {
			name string
			id   string
		}{
			{name: "a local ID", id: "u_f4958e9cd27a553b08092c790ea44fbb"},
			{name: "the empty string", id: ""},
			{name: "a handle", id: "alice.example.com"},
			{name: "a handle with an at sign", id: "@alice.example.com"},
			{name: "a DID in upper case", id: "DID:PLC:QWERTYUIOPASDFGHJKLZXCVB"},
			{name: "a DID with leading whitespace", id: " did:plc:qwertyuiopasdfghjklzxcvb"},
			{name: "the prefix alone", id: "did:"},
			{name: "a DID without a method-specific ID", id: "did:plc:"},
			{name: "a DID without a method", id: "did::qwertyuiopasdfghjklzxcvb"},
			{name: "a DID with an upper-case method", id: "did:PLC:qwertyuiopasdfghjklzxcvb"},
		}

		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				db := sqlitetest.NewDatabase(t)

				err := db.H.Exec(t.Context(), `insert into users (id) values (?)`, test.id)
				is.True(t, err != nil, "insert must fail")
				is.True(t, isCheckConstraintError(err), "must fail on the check constraint, got: "+errString(err))
			})
		}
	})

	t.Run("accepts a did:plc and a did:web id", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t)

		err := db.H.Exec(t.Context(), `insert into users (id) values (?), (?)`,
			"did:plc:abcdefghijklmnopqrstuvwx", "did:web:glitter.example.com")
		is.NotError(t, err)
	})

	t.Run("has no default id", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t)

		err := db.H.Exec(t.Context(), `insert into users (handle) values ('nobody.example.com')`)
		is.True(t, err != nil && strings.Contains(err.Error(), "NOT NULL constraint failed: users.id"),
			"insert without an id must fail on not null, got: "+errString(err))
	})

	t.Run("rejects a handle that is empty or the invalid placeholder", func(t *testing.T) {
		tests := []struct {
			name   string
			handle string
		}{
			{name: "the empty string", handle: ""},
			{name: "the protocol's placeholder", handle: "handle.invalid"},
			{name: "the protocol's placeholder in upper case", handle: "HANDLE.INVALID"},
		}

		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				db := sqlitetest.NewDatabase(t)

				err := db.H.Exec(t.Context(), `insert into users (id, handle) values (?, ?)`, adminID, test.handle)
				is.True(t, err != nil, "insert must fail")
				is.True(t, isCheckConstraintError(err), "must fail on the check constraint, got: "+errString(err))
			})
		}
	})

	t.Run("accepts a null handle and a normal handle", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t)

		err := db.H.Exec(t.Context(), `insert into users (id, handle) values (?, null), (?, ?)`,
			"did:plc:abcdefghijklmnopqrstuvwx", "did:plc:bcdefghijklmnopqrstuvwxy", "rave.example.com")
		is.NotError(t, err)
	})

	t.Run("lets two users hold the same cached handle", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t)

		_, err := db.UpsertUser(t.Context(), "did:plc:abcdefghijklmnopqrstuvwx", new("glitter.example.com"))
		is.NotError(t, err)
		_, err = db.UpsertUser(t.Context(), "did:plc:bcdefghijklmnopqrstuvwxy", new("glitter.example.com"))
		is.NotError(t, err)

		var count int
		err = db.H.Get(t.Context(), &count, `select count(*) from users where handle = 'glitter.example.com'`)
		is.NotError(t, err)
		is.Equal(t, 2, count)
	})
}

func TestDatabase_UpsertUser(t *testing.T) {
	t.Run("creates an active user with the given handle on first call", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t)

		user, err := db.UpsertUser(t.Context(), "did:plc:abcdefghijklmnopqrstuvwx", new("newcomer.example.com"))
		is.NotError(t, err)
		is.Equal(t, model.UserID("did:plc:abcdefghijklmnopqrstuvwx"), user.ID)
		is.NotNil(t, user.Handle)
		is.Equal(t, "newcomer.example.com", *user.Handle)
		is.True(t, user.Active)
		is.True(t, !user.Created.T.IsZero(), "created is set")
		is.True(t, !user.Updated.T.IsZero(), "updated is set")

		stored, err := db.GetUser(t.Context(), user.ID)
		is.NotError(t, err)
		requireSameUser(t, stored, user)
	})

	t.Run("creates a user without a handle", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t)

		user, err := db.UpsertUser(t.Context(), "did:web:glitter.example.com", nil)
		is.NotError(t, err)
		is.Nil(t, user.Handle)
		is.True(t, user.Active)
	})

	t.Run("updates the handle of an existing user, bumps updated, and leaves created alone", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t)

		err := db.H.Exec(t.Context(), `insert into users (id, handle, created, updated) values (?, ?, ?, ?)`,
			"did:plc:abcdefghijklmnopqrstuvwx", "old.example.com", "2000-01-01T00:00:00.000Z", "2000-01-01T00:00:00.000Z")
		is.NotError(t, err)

		user, err := db.UpsertUser(t.Context(), "did:plc:abcdefghijklmnopqrstuvwx", new("new.example.com"))
		is.NotError(t, err)
		is.NotNil(t, user.Handle)
		is.Equal(t, "new.example.com", *user.Handle)
		is.Equal(t, "2000-01-01T00:00:00.000Z", user.Created.String())
		is.True(t, user.Updated.T.After(user.Created.T), "updated is bumped")
		is.True(t, user.Active, "user is still active")

		stored, err := db.GetUser(t.Context(), user.ID)
		is.NotError(t, err)
		requireSameUser(t, stored, user)
	})

	t.Run("leaves updated alone when the handle is unchanged", func(t *testing.T) {
		tests := []struct {
			name   string
			handle *string
		}{
			{name: "a handle", handle: new("same.example.com")},
			{name: "no handle", handle: nil},
		}

		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				db := sqlitetest.NewDatabase(t)

				err := db.H.Exec(t.Context(), `insert into users (id, handle, created, updated) values (?, ?, ?, ?)`,
					"did:plc:abcdefghijklmnopqrstuvwx", test.handle, "2000-01-01T00:00:00.000Z", "2000-01-01T00:00:00.000Z")
				is.NotError(t, err)

				user, err := db.UpsertUser(t.Context(), "did:plc:abcdefghijklmnopqrstuvwx", test.handle)
				is.NotError(t, err)
				is.Equal(t, handleString(test.handle), handleString(user.Handle))
				is.Equal(t, "2000-01-01T00:00:00.000Z", user.Updated.String())
			})
		}
	})

	t.Run("sets the handle to null when absent, which round-trips through GetUser", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t, sqlitetest.WithFixtures("admin"))

		user, err := db.UpsertUser(t.Context(), adminID, nil)
		is.NotError(t, err)
		is.Nil(t, user.Handle)

		stored, err := db.GetUser(t.Context(), adminID)
		is.NotError(t, err)
		is.Nil(t, stored.Handle)

		var isNull bool
		err = db.H.Get(t.Context(), &isNull, `select handle is null from users where id = ?`, adminID)
		is.NotError(t, err)
		is.True(t, isNull, "handle is stored as null")
	})

	t.Run("never reactivates a user who has been deactivated", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t, sqlitetest.WithFixtures("admin"))

		err := db.H.Exec(t.Context(), `update users set active = 0 where id = ?`, adminID)
		is.NotError(t, err)

		user, err := db.UpsertUser(t.Context(), adminID, new("reformed.example.com"))
		is.NotError(t, err)
		is.True(t, !user.Active, "returned user is still inactive")

		active, err := db.IsUserActive(t.Context(), adminID)
		is.NotError(t, err)
		is.True(t, !active, "stored user is still inactive")
	})

	t.Run("rejects an id that is not a DID", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t)

		_, err := db.UpsertUser(t.Context(), "alice.example.com", new("alice.example.com"))
		is.True(t, isCheckConstraintError(err), "must fail on the check constraint, got: "+errString(err))
	})
}

func TestDatabase_GetUser(t *testing.T) {
	t.Run("gets the admin user", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t, sqlitetest.WithFixtures("admin"))

		user, err := db.GetUser(t.Context(), adminID)
		is.NotError(t, err)
		is.Equal(t, adminID, user.ID)
		is.NotNil(t, user.Handle)
		is.Equal(t, "admin.example.com", *user.Handle)
		is.True(t, user.Active)
		is.True(t, !user.Created.T.IsZero(), "created is set")
		is.True(t, !user.Updated.T.IsZero(), "updated is set")
	})

	t.Run("does not get nonexistent user", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t, sqlitetest.WithFixtures("admin"))

		_, err := db.GetUser(t.Context(), "did:plc:nobodyhomenobodyhomenobo")
		is.Error(t, model.ErrorUserNotFound, err)
	})
}

func TestDatabase_IsUserActive(t *testing.T) {
	t.Run("returns true for an active user", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t, sqlitetest.WithFixtures("admin"))

		active, err := db.IsUserActive(t.Context(), adminID)
		is.NotError(t, err)
		is.True(t, active)
	})

	t.Run("returns false for a user who has been deactivated", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t, sqlitetest.WithFixtures("admin"))

		err := db.H.Exec(t.Context(), `update users set active = 0 where id = ?`, adminID)
		is.NotError(t, err)

		active, err := db.IsUserActive(t.Context(), adminID)
		is.NotError(t, err)
		is.True(t, !active)
	})

	t.Run("returns ErrorUserNotFound for a nonexistent user", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t, sqlitetest.WithFixtures("admin"))

		active, err := db.IsUserActive(t.Context(), "did:plc:nobodyhomenobodyhomenobo")
		is.Error(t, model.ErrorUserNotFound, err)
		is.True(t, !active)
	})
}

func TestDatabase_GetPermissions(t *testing.T) {
	t.Run("returns the permissions of every role the user has, once each, and no others", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t, sqlitetest.WithFixtures("admin"))

		// The admin has the admin and moderator roles, which share hide_post. The cat sitter role,
		// held only by another user, grants feed_cat, which must not reach the admin.
		err := db.H.Exec(t.Context(), `
			insert into roles (role) values ('moderator'), ('cat_sitter');
			insert into users (id, handle) values ('did:web:cats.example.com', 'cats.example.com');
			insert into users_roles (user_id, role) values
				('did:plc:qwertyuiopasdfghjklzxcvb', 'moderator'), ('did:web:cats.example.com', 'cat_sitter');
			insert into permissions (permission) values ('hide_post'), ('ban_user'), ('label_post'), ('feed_cat');
			insert into roles_permissions (role, permission) values
				('admin', 'hide_post'), ('admin', 'ban_user'),
				('moderator', 'hide_post'), ('moderator', 'label_post'),
				('cat_sitter', 'feed_cat')`)
		is.NotError(t, err)

		permissions, err := db.GetPermissions(t.Context(), adminID)
		is.NotError(t, err)
		slices.Sort(permissions)
		is.EqualSlice(t, []model.Permission{"ban_user", "hide_post", "label_post"}, permissions)
	})

	t.Run("returns no permissions for a user whose roles have none", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t, sqlitetest.WithFixtures("admin"))

		permissions, err := db.GetPermissions(t.Context(), adminID)
		is.NotError(t, err)
		is.Equal(t, 0, len(permissions))
	})
}

// isCheckConstraintError reports whether err is a SQLite check constraint failure.
func isCheckConstraintError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "CHECK constraint failed")
}

func errString(err error) string {
	if err == nil {
		return "<nil>"
	}
	return err.Error()
}

// requireSameUser fails the test unless expected and actual hold the same values, comparing handles by value.
func requireSameUser(t *testing.T, expected, actual model.User) {
	t.Helper()

	is.Equal(t, expected.ID, actual.ID, "id")
	is.Equal(t, handleString(expected.Handle), handleString(actual.Handle), "handle")
	is.Equal(t, expected.Created.String(), actual.Created.String(), "created")
	is.Equal(t, expected.Updated.String(), actual.Updated.String(), "updated")
	is.Equal(t, expected.Active, actual.Active, "active")
}

func handleString(h *string) string {
	if h == nil {
		return "<null>"
	}
	return *h
}
