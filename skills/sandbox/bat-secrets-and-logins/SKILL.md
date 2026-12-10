---
name: bat-secrets-and-logins
description: API keys, tokens, passwords and website sign-ins in a båt sandbox. Use when the user wants to give you an API key (OpenAI, Stripe, AWS, a database URL), asks where to put secrets or a .env file, pastes a password or key into the chat, or wants you to sign in to a website or account (Gmail, a bank, a company tool) in the browser.
---

# Secrets and sign-ins

## API keys and other secrets

The best place is **Settings → Environment** in the dashboard ($BAT_URL/settings). The user adds a name and value there (for example `OPENAI_API_KEY`), and it reaches every one of their sandboxes as an environment variable, without passing through the chat. Running sandboxes get it within seconds; open a new shell or restart the app to pick it up (`bash -l` or `source /etc/bat/env`). Check with `test -n "$OPENAI_API_KEY" && echo set`, never by printing the value.

For one project only, a `.env` file in the project works: have the user type it in the Terminal tab ($BAT_URL/sandboxes/$BAT_SANDBOX_NAME?tab=terminal) so it stays out of the chat, and make sure `.env` is in `.gitignore` before any commit.

If the user pastes a secret into the chat anyway, use it if they want you to, never repeat it back, never commit it, and tell them once that it is now in the conversation history, so they should rotate it if it matters.

## Signing in to websites

You never type the user's passwords, even if they give them to you. Instead:

1. Open the sign-in page in Chrome on this sandbox's screen.
2. Send the screen's link, $BAT_URL/sandboxes/$BAT_SANDBOX_NAME?tab=desktop, and ask the user to sign in there themselves, including any code sent to their phone or captcha, and tell you when done.
3. Continue in the same browser.

How long a sign-in lasts depends on the window:

- A page you opened with the `browser` MCP server is in an isolated window, so the sign-in lasts for this session only.
- For a sign-in that should last, ask the user to sign in in an ordinary Chrome window on the desktop (the Chrome icon). That profile (`~/.config/bat-chrome`) keeps cookies across sessions and restarts, and `agent-browser connect 9222` works in it.
- Sign-ins belong to this sandbox. A template saved after signing in carries them to sandboxes made from it.

If the user would rather not sign in on this machine, ask for an export, an API key, or the specific data instead.
