package sqlite_test

import (
	"slices"
	"testing"

	"maragu.dev/is"

	"app/model"
	"app/sqlitetest"
)

func TestDatabase_GetUser(t *testing.T) {
	t.Run("gets the admin user", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t, sqlitetest.WithFixtures("admin"))

		user, err := db.GetUser(t.Context(), "u_f4958e9cd27a553b08092c790ea44fbb")
		is.NotError(t, err)
		is.Equal(t, model.UserID("u_f4958e9cd27a553b08092c790ea44fbb"), user.ID)
		is.Equal(t, "Admin", user.Name)
		is.True(t, user.Active)
		is.True(t, !user.Created.T.IsZero(), "created is set")
		is.True(t, !user.Updated.T.IsZero(), "updated is set")
	})

	t.Run("does not get nonexistent user", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t, sqlitetest.WithFixtures("admin"))

		_, err := db.GetUser(t.Context(), "u_nonexistent")
		is.Error(t, model.ErrorUserNotFound, err)
	})
}

func TestDatabase_IsUserActive(t *testing.T) {
	t.Run("returns true for an active user", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t, sqlitetest.WithFixtures("admin"))

		active, err := db.IsUserActive(t.Context(), "u_f4958e9cd27a553b08092c790ea44fbb")
		is.NotError(t, err)
		is.True(t, active)
	})

	t.Run("returns false for a user who has been deactivated", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t, sqlitetest.WithFixtures("admin"))

		err := db.H.Exec(t.Context(), `update users set active = 0 where id = ?`, "u_f4958e9cd27a553b08092c790ea44fbb")
		is.NotError(t, err)

		active, err := db.IsUserActive(t.Context(), "u_f4958e9cd27a553b08092c790ea44fbb")
		is.NotError(t, err)
		is.True(t, !active)
	})

	t.Run("returns ErrorUserNotFound for a nonexistent user", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t, sqlitetest.WithFixtures("admin"))

		active, err := db.IsUserActive(t.Context(), "u_nonexistent")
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
			insert into users (id, name) values ('u_cat', 'Cat Sitter');
			insert into users_roles (user_id, role) values
				('u_f4958e9cd27a553b08092c790ea44fbb', 'moderator'), ('u_cat', 'cat_sitter');
			insert into permissions (permission) values ('hide_post'), ('ban_user'), ('label_post'), ('feed_cat');
			insert into roles_permissions (role, permission) values
				('admin', 'hide_post'), ('admin', 'ban_user'),
				('moderator', 'hide_post'), ('moderator', 'label_post'),
				('cat_sitter', 'feed_cat')`)
		is.NotError(t, err)

		permissions, err := db.GetPermissions(t.Context(), "u_f4958e9cd27a553b08092c790ea44fbb")
		is.NotError(t, err)
		slices.Sort(permissions)
		is.EqualSlice(t, []model.Permission{"ban_user", "hide_post", "label_post"}, permissions)
	})

	t.Run("returns no permissions for a user whose roles have none", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t, sqlitetest.WithFixtures("admin"))

		permissions, err := db.GetPermissions(t.Context(), "u_f4958e9cd27a553b08092c790ea44fbb")
		is.NotError(t, err)
		is.Equal(t, 0, len(permissions))
	})
}
