package sqlitetest_test

import (
	"strings"
	"testing"

	"maragu.dev/is"

	"app/sqlitetest"
)

func TestNewDatabase(t *testing.T) {
	t.Run("can get a new database and get the sqlite version and migration id", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t)

		var version string
		err := db.H.Get(t.Context(), &version, "select sqlite_version()")
		is.NotError(t, err)
		is.True(t, strings.HasPrefix(version, "3."))

		var migration string
		err = db.H.Get(t.Context(), &migration, "select version from migrations")
		is.NotError(t, err)
		is.True(t, migration != "")
	})

	t.Run("migrates down to only the migrations table", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t)

		err := db.H.MigrateDown(t.Context())
		is.NotError(t, err)

		var tables []string
		err = db.H.Select(t.Context(), &tables, `select name from sqlite_schema where type = 'table' and name not glob 'sqlite_*' order by name`)
		is.NotError(t, err)
		is.EqualSlice(t, []string{"migrations"}, tables)
	})
}
