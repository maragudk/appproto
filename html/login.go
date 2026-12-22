package html

import (
	. "maragu.dev/gomponents"
	. "maragu.dev/gomponents/html"
)

type LoginPageProps struct {
	PageProps
	// Handle as the user typed it, to show again after an error.
	Handle string
	// Redirect is the local path to send the user to after signing in.
	Redirect string
	// Error to show, if any.
	Error string
}

func LoginPage(props LoginPageProps) Node {
	props.Title = "Sign in"
	props.HideAuth = true

	return Page(props.PageProps,
		Div(Class("max-w-md mx-auto space-y-6"),
			H1(Class("text-4xl font-bold"), Text("Sign in")),
			P(Text("Use your Bluesky account, or any other account on the AT Protocol. You enter your password on your account’s own server, and not here.")),

			If(props.Error != "",
				P(Role("alert"), Class("rounded-md bg-red-50 dark:bg-red-900 p-4 text-red-700 dark:text-white"), Text(props.Error)),
			),

			Form(Action("/login"), Method("post"), Class("space-y-4"),
				Input(Type("hidden"), Name("redirect"), Value(props.Redirect)),
				Div(Class("space-y-2"),
					Label(For("handle"), Class("block font-medium"), Text("Handle")),
					Input(ID("handle"), Type("text"), Name("handle"), Value(props.Handle), Placeholder("you.bsky.social"), Required(),
						AutoFocus(), AutoComplete("username"), Attr("autocapitalize", "none"), Attr("autocorrect", "off"), Attr("spellcheck", "false"),
						Class("block w-full rounded-md border border-gray-300 dark:border-gray-600 bg-white dark:bg-gray-700 px-3 py-2 focus:outline-2 focus:outline-primary-600"),
					),
				),
				Button(Type("submit"), Class("w-full cursor-pointer rounded-md bg-primary-600 hover:bg-primary-500 px-3 py-2 font-medium text-white"),
					Text("Sign in"),
				),
			),
		),
	)
}

type LoginFailedPageProps struct {
	PageProps
	// Message that says what happened, in words for the user.
	Message string
}

func LoginFailedPage(props LoginFailedPageProps) Node {
	props.Title = "Couldn’t sign in"
	props.HideAuth = true

	return Page(props.PageProps,
		Div(Class("max-w-md mx-auto space-y-6"),
			H1(Class("text-4xl font-bold"), Text("Couldn’t sign in")),
			P(Role("alert"), Text(props.Message)),
			P(a(Href("/login"), Text("Try to sign in again"))),
		),
	)
}
