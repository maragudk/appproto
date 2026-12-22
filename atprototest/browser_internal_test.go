package atprototest

import (
	"os"
	"path/filepath"
	"testing"

	"maragu.dev/is"
)

func TestBrowserPath(t *testing.T) {
	// install empty programs with the given names in a directory that is the whole PATH.
	install := func(t *testing.T, names ...string) string {
		t.Helper()

		dir := t.TempDir()
		for _, name := range names {
			is.NotError(t, os.WriteFile(filepath.Join(dir, name), nil, 0o755))
		}
		t.Setenv("PATH", dir)
		return dir
	}

	t.Run("should prefer Chrome to Chromium", func(t *testing.T) {
		t.Setenv("CHROME_PATH", "")
		dir := install(t, "chromium", "google-chrome")

		path, err := browserPath()
		is.NotError(t, err)
		is.Equal(t, filepath.Join(dir, "google-chrome"), path)
	})

	t.Run("should leave the choice to chromedp if Chrome isn't on the PATH", func(t *testing.T) {
		t.Setenv("CHROME_PATH", "")
		install(t, "chromium")

		path, err := browserPath()
		is.NotError(t, err)
		is.Equal(t, "", path)
	})

	t.Run("should prefer the browser in CHROME_PATH to Chrome", func(t *testing.T) {
		dir := install(t, "chromium", "google-chrome")
		t.Setenv("CHROME_PATH", filepath.Join(dir, "chromium"))

		path, err := browserPath()
		is.NotError(t, err)
		is.Equal(t, filepath.Join(dir, "chromium"), path)
	})

	t.Run("should return an error if there is no browser at CHROME_PATH", func(t *testing.T) {
		dir := install(t, "google-chrome")
		t.Setenv("CHROME_PATH", filepath.Join(dir, "chromium"))

		_, err := browserPath()
		is.Error(t, os.ErrNotExist, err)
	})
}
