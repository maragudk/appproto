package html

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"maragu.dev/glue/html"
	. "maragu.dev/gomponents"
	data "maragu.dev/gomponents-datastar"
	. "maragu.dev/gomponents/components"
	. "maragu.dev/gomponents/html"

	"app/model"
)

var hashOnce sync.Once
var appCSSPath, appJSPath string
var datastarJSPath string

func Page(props PageProps, body ...Node) Node {
	hashOnce.Do(func() {
		appCSSPath = getHashedPath("public/styles/app.css")
		appJSPath = getHashedPath("public/scripts/app.js")

		datastarJSPath = getHashedPath("public/scripts/datastar.js")
	})

	return HTML5(HTML5Props{
		Title:       props.Title,
		Description: props.Description,
		Language:    "en",
		Head: Group{
			Link(Rel("stylesheet"), Href(appCSSPath)),
			Script(Type("module"), Src(datastarJSPath), Defer()),
			Script(Src(appJSPath), Defer()),
			// The URL of the OAuth callback has secrets in it, so keep other people's scripts off its pages.
			If(props.R == nil || props.R.URL.Path != "/oauth/callback",
				Script(Src("https://cdn.usefathom.com/script.js"), Data("site", "123"), Defer()),
			),
			html.FavIcons("app"),
		},
		HTMLAttrs: Group{Class("scheme-light dark:scheme-dark")},
		Body: Group{Class("bg-primary-600 text-gray-900 dark:text-white"),
			Div(Class("min-h-dvh flex flex-col justify-between"),
				header(props),
				Div(Class("grow bg-white dark:bg-gray-800 h-auto"),
					container(true,
						Group(body),
					),
				),
				Div(Class("bg-white dark:bg-gray-800"),
					footer(),
				),
			),
		},
	})
}

func header(props PageProps) Node {
	return Div(
		container(false,
			If(!props.HideAuth,
				Div(Class("flex items-center justify-end space-x-4 sm:space-x-8 py-2 text-white"),
					auth(props),
				),
			),
		),
	)
}

// auth is who is signed in and a way out, or else a way in.
func auth(props PageProps) Node {
	if props.UserID == nil {
		return A(Href("/login"), Class("hover:text-primary-200"), Text("Sign in"))
	}

	// The DID stands in for the handle if the user has none, or isn't in the context.
	name := string(*props.UserID)
	if user := model.UserFromContext(props.Ctx); user != nil && user.Handle != nil {
		name = "@" + *user.Handle
	}

	return Group{
		Span(Class("truncate"), Text(name)),
		Form(Action("/logout"), Method("post"),
			Button(Type("submit"), Class("cursor-pointer whitespace-nowrap hover:text-primary-200"), Text("Sign out")),
		),
	}
}

func footer() Node {
	return Div(
		container(false,
			Div(Class("flex items-center justify-center space-x-4 sm:space-x-8 py-2"),
				data.Init("console.log('Datastar loaded')"),
				a(Href("https://www.maragu.dev"), Text("by maragu")),
			),
		),
	)
}

func a(children ...Node) Node {
	return A(Class("text-primary-600 hover:text-primary-400 dark:text-white dark:hover:text-gray-700"), Group(children))
}

func container(padY bool, children ...Node) Node {
	return Div(
		Classes{
			"max-w-7xl mx-auto h-full": true,
			"px-4 sm:px-6 lg:px-8":     true,
			"py-4 md:py-8":             padY,
		},
		Group(children),
	)
}

func getHashedPath(path string) string {
	externalPath := strings.TrimPrefix(path, "public")
	ext := filepath.Ext(path)
	if ext == "" {
		panic("no extension found")
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Sprintf("%v.x%v", strings.TrimSuffix(externalPath, ext), ext)
	}

	return fmt.Sprintf("%v.%x%v", strings.TrimSuffix(externalPath, ext), sha256.Sum256(data), ext)
}
