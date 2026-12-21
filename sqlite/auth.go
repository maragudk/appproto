package sqlite

import (
	"context"
	"errors"

	"maragu.dev/glue/sql"

	"app/model"
)

func (d *Database) GetUser(ctx context.Context, id model.UserID) (model.User, error) {
	var u model.User
	if err := d.H.Get(ctx, &u, `select * from users where id = ?`, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return u, model.ErrorUserNotFound
		}
		return u, err
	}

	return u, nil
}

// UpsertUser with the given ID and handle, returning the resulting user.
// A new user is created active. For an existing user, only the handle is set, to null if handle is nil,
// so a deactivated user stays deactivated. An unchanged handle leaves the row, and its updated timestamp, alone.
func (d *Database) UpsertUser(ctx context.Context, id model.UserID, handle *string) (model.User, error) {
	var u model.User
	err := d.H.InTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		query := `
			insert into users (id, handle) values (?, ?)
			on conflict (id) do update set handle = excluded.handle
			where users.handle is not excluded.handle`
		if err := tx.Exec(ctx, query, id, handle); err != nil {
			return err
		}

		// Read the row back instead of using a returning clause, which would miss the updated timestamp
		// set by the users_updated_timestamp trigger.
		return tx.Get(ctx, &u, `select * from users where id = ?`, id)
	})
	return u, err
}

func (d *Database) IsUserActive(ctx context.Context, id model.UserID) (bool, error) {
	var active bool
	query := `select active from users where id = ?`
	if err := d.H.Get(ctx, &active, query, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, model.ErrorUserNotFound
		}
		return false, err
	}
	return active, nil
}

func (d *Database) GetPermissions(ctx context.Context, id model.UserID) ([]model.Permission, error) {
	var permissions []model.Permission
	query := `
		select distinct rp.permission
		from users_roles ur
			join roles_permissions rp on ur.role = rp.role
		where ur.user_id = ?
		`

	if err := d.H.Select(ctx, &permissions, query, id); err != nil {
		return nil, err
	}

	return permissions, nil
}
