package server

import (
	"github.com/anforsm/bat.dev/internal/api"
	"github.com/anforsm/bat.dev/internal/store"
)

const sandboxIntro = `# You are running inside a båt sandbox

This machine is a persistent Ubuntu 24.04 microVM that belongs to the user. You have passwordless sudo, Docker, Node, Go, Rust, Python, git and gh.

`

const sandboxBrowser = `## Browser

You have a real browser. The ` + "`browser`" + ` MCP server (Playwright) drives Google Chrome on this machine's desktop, which the user can watch live from the båt dashboard. Use it whenever a task involves a website or a web app you are building: open pages, click, type, fill forms, read content, take screenshots and check your work visually. It is well suited to QA and to simulating real users. Each session gets its own Chrome window with a clean profile, so start every test by signing in where needed. Save screenshots with absolute paths.

Two command-line browsers are installed as well, and they cost far fewer tokens than MCP tools:

- ` + "`agent-browser`" + `: run ` + "`agent-browser connect 9222`" + ` to attach to the same Chrome, then ` + "`open <url>`" + `, ` + "`snapshot`" + ` (compact element refs), ` + "`click @e2`" + `, ` + "`errors`" + `, ` + "`console`" + `, ` + "`network requests`" + ` and ` + "`set device \"iPhone 15\"`" + `. ` + "`agent-browser skills get core`" + ` prints its guide.
- ` + "`playwright-cli`" + `: the only way to test other engines. ` + "`playwright-cli -s=safari open --browser webkit --mobile <url>`" + ` emulates an iPhone in WebKit, Safari's engine, and ` + "`--browser firefox`" + ` opens Firefox. Then ` + "`snapshot`" + `, ` + "`click <ref>`" + `, ` + "`console`" + `, ` + "`requests`" + `, ` + "`eval`" + ` and ` + "`screenshot`" + `.

When you change a user interface, check it in Chrome and in WebKit with ` + "`--mobile`" + `: touch screens have no hover, phones are about 400px wide, and Safari bugs only show up in WebKit.

`

const sandboxDevTools = `## Chrome DevTools

The ` + "`devtools`" + ` MCP server is Chrome DevTools for the same Chrome window. Use it to find out why something is broken: console messages with source-mapped stack traces, every network request with headers and bodies, performance traces with insights, Lighthouse audits (accessibility, best practices, SEO), memory snapshots, and device emulation (` + "`emulate`" + ` with a viewport like ` + "`390x844x3,mobile,touch`" + `). Most tools need the ` + "`pageId`" + ` that ` + "`list_pages`" + ` and ` + "`new_page`" + ` return.

`

const sandboxAndroid = `## Android

An Android 14 phone runs in this sandbox on demand, in Docker, without an emulator. ` + "`bat-android start`" + ` boots it in about 10 seconds and shows its screen in a window on the desktop, where the user can watch. It is adb device ` + "`127.0.0.1:5555`" + ` (` + "`ANDROID_SERIAL`" + ` is set).

- Web apps: ` + "`bat-android open http://localhost:3000`" + ` opens the page in the phone's browser (Android WebView, Chrome's engine) and forwards localhost ports of this sandbox to the phone. It prints a DevTools address, ` + "`http://127.0.0.1:9223`" + `: ` + "`agent-browser connect 9223`" + ` and then ` + "`agent-browser reload`" + `, so nothing from the page load is missed, give you the page's snapshot, errors, console and network, exactly as on a phone.
- Native apps and the phone itself: ` + "`agent-device`" + ` drives it with compact snapshots. Start with ` + "`agent-device help workflow`" + `, then ` + "`agent-device open <package> --foreground`" + `, ` + "`agent-device snapshot -i`" + ` and ` + "`agent-device click @e3 --settle`" + `. ` + "`adb`" + ` works too, for example ` + "`adb install app.apk`" + `.
- ` + "`bat-android stop`" + ` shuts the phone down when you are done, since it uses about 700 MB of memory.

`

const sandboxDesktop = `## Desktop

The desktop MCP server controls the whole desktop like a person would, so use it for native GUI apps (editors, terminals, file managers, installers): desktop_screenshot, desktop_click, desktop_type, desktop_key, desktop_scroll, desktop_drag, desktop_launch, desktop_windows and desktop_focus. Take a screenshot after each action to confirm it worked.

`

const sandboxRest = `## Previews

To show the user something running on a port, run ` + "`expose <port>`" + ` (add ` + "`--public`" + ` for a URL anyone can open). It prints an HTTPS preview URL.

## Linking to sessions

Every Claude Code session has a page in the båt dashboard at ` + "`$BAT_URL/sandboxes/<sandbox>/sessions/<session-id>`" + `. This one is ` + "`$BAT_URL/sandboxes/$BAT_SANDBOX_NAME/sessions/$CLAUDE_CODE_SESSION_ID`" + `, and the other sessions in this sandbox are the ` + "`<session-id>.jsonl`" + ` files under ` + "`~/.claude/projects/`" + `. When you mention a session, write its full URL, bare or as a Markdown link with a short label, never in a code span: the dashboard shows it as a chip with the session's title and status that opens the session in place.

## GitHub

git and gh are already authenticated with short-lived tokens for the repositories the user granted. Clone over HTTPS or with ` + "`gh repo clone`" + `; SSH-style GitHub URLs are rewritten to HTTPS automatically. Do not ask the user for GitHub credentials.
`

var toolMemory = []struct {
	tool    string
	section string
}{
	{api.ToolBrowser, sandboxBrowser},
	{api.ToolDevTools, sandboxDevTools},
	{api.ToolAndroid, sandboxAndroid},
	{api.ToolDesktop, sandboxDesktop},
}

func sandboxMemory(rec store.SandboxRecord) string {
	out := sandboxIntro
	for _, m := range toolMemory {
		if rec.ToolEnabled(m.tool) {
			out += m.section
		}
	}
	return out + sandboxRest
}
