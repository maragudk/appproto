package atprototest

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// Browser is a headless Chromium that can reach the network. Each one has cookies of its own.
type Browser struct {
	ctx context.Context
}

// BrowserAction for a [Browser] to do.
type BrowserAction = chromedp.Action[chromedp.Void]

// NewBrowser for testing, which is closed when the test ends.
//
// It's the browser in the CHROME_PATH environment variable, or else Chrome or Chromium from where they are usually
// installed, preferably Chrome. The test fails if there is none.
func (n *Network) NewBrowser(t *testing.T) *Browser {
	t.Helper()

	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		// The browser doesn't trust the network's certificate authority.
		chromedp.IgnoreCertErrors,
		chromedp.Flag("host-resolver-rules", fmt.Sprintf("MAP *.localhost:443 %v, MAP *.test:443 %v", n.Address, n.Address)),
	)
	path, err := browserPath()
	if err != nil {
		t.Fatal(err)
	}
	if path != "" {
		opts = append(opts, chromedp.ExecPath(path))
	}

	ctx, cancel := chromedp.NewExecAllocator(t.Context(), opts...)
	t.Cleanup(cancel)
	ctx, cancel = chromedp.NewContext(ctx, chromedp.WithLogf(t.Logf))
	t.Cleanup(cancel)

	// Doing nothing starts the browser. It lives for as long as this context, so there can be no timeout on it.
	if err := chromedp.Do(ctx); err != nil {
		t.Fatalf("error starting a browser: %v\nIf there is none, or it's the wrong one, install Chrome or set CHROME_PATH to the path of a Chrome or Chromium binary.", err)
	}
	return &Browser{ctx: ctx}
}

// browserPath to start the browser from, or the empty string to leave the choice to chromedp.
//
// On its own, chromedp prefers Chromium to Chrome. On Ubuntu, AppArmor only lets programs that it has a profile for use
// the sandbox. Chrome from Google's package has one, but a Chromium that was just unpacked somewhere, like the one on
// GitHub's runners, doesn't, and refuses to start. So prefer Chrome, which works without turning the sandbox off.
func browserPath() (string, error) {
	if path := os.Getenv("CHROME_PATH"); path != "" {
		path, err := exec.LookPath(path)
		if err != nil {
			return "", fmt.Errorf("no browser at CHROME_PATH: %w", err)
		}
		return path, nil
	}
	if path, err := exec.LookPath("google-chrome"); err == nil {
		return path, nil
	}
	return "", nil
}

// Do the actions as one step of a test. If they fail, the test does too, and the error says where the browser was.
// There is also a screenshot of it if the test runs with -artifacts.
func (b *Browser) Do(t *testing.T, step string, actions ...BrowserAction) {
	t.Helper()

	ctx, cancel := context.WithTimeout(b.ctx, time.Minute)
	defer cancel()
	err := chromedp.Do(ctx, actions...)
	if err == nil {
		return
	}

	ctx, cancel = context.WithTimeout(b.ctx, 10*time.Second)
	defer cancel()
	page, pageErr := chromedp.Run(ctx, chromedp.Evaluate[string](`location.origin + location.pathname + "\n" + document.body.innerText`))
	if pageErr != nil {
		page = pageErr.Error()
	}
	if screenshot, err := chromedp.Run(ctx, chromedp.CaptureScreenshot()); err != nil {
		t.Logf("error taking screenshot: %v", err)
	} else if err := os.WriteFile(filepath.Join(t.ArtifactDir(), "failure.png"), screenshot, 0o644); err != nil {
		t.Logf("error writing screenshot: %v", err)
	}
	t.Fatalf("%v: %v\nThe browser was at %v", step, err, page)
}

// Text that is visible in the element matching the selector.
func (b *Browser) Text(t *testing.T, selector string) string {
	t.Helper()

	var text string
	b.Do(t, "get text of "+selector, func(ctx context.Context, target *chromedp.Target) (v chromedp.Void, err error) {
		text, err = chromedp.Text(selector)(ctx, target)
		return v, err
	})
	return text
}

// Path and query of the page that the browser is on.
func (b *Browser) Path(t *testing.T) string {
	t.Helper()

	var path string
	b.Do(t, "get path", func(ctx context.Context, target *chromedp.Target) (v chromedp.Void, err error) {
		path, err = chromedp.Evaluate[string](`location.pathname + location.search`)(ctx, target)
		return v, err
	})
	return path
}

// WaitLoaded until the element matching the selector is visible and its document has finished loading.
//
// Use it after a click that navigates, before acting on anything on the new page. The IDs of all nodes in a document
// change when its DOMContentLoaded event fires, and deferred scripts can delay the event until after elements are
// visible. An action that straddles it fails with "Could not find node with given id".
func WaitLoaded(selector string) BrowserAction {
	return chromedp.Steps(
		// The poll doesn't survive a navigation, so make sure that the new document is there first.
		chromedp.WaitVisible(selector),
		chromedp.Poll[chromedp.Void](`document.readyState === "complete"`),
	)
}

// ClickButton with exactly the given text, once it's enabled.
//
// The PDS's pages show buttons that are disabled at first, for a frame or so. A click on one does nothing.
func ClickButton(text string) BrowserAction {
	return chromedp.Click(fmt.Sprintf(`//button[normalize-space()=%q and not(@disabled)]`, text))
}

// Authorize an app on the PDS's OAuth pages, by signing in with the account's password and approving. The browser must
// be on its way there, and is on its way back to the app afterwards.
func (a Account) Authorize() BrowserAction {
	return chromedp.Steps(a.SignIn(), ClickButton("Authorize"))
}

// Deny is like [Account.Authorize], but declines instead of approving.
func (a Account) Deny() BrowserAction {
	return chromedp.Steps(a.SignIn(), ClickButton("Deny access"))
}

// SignIn on the PDS's sign-in page, and stop at the consent page that comes after it. The browser must be on its way
// there.
func (a Account) SignIn() BrowserAction {
	return chromedp.Steps(
		WaitLoaded(`input[type="password"]`),
		chromedp.SendKeys(`input[type="password"]`, a.Password),
		ClickButton("Sign in"),
		chromedp.WaitVisible(`//button[normalize-space()="Authorize"]`),
	)
}
