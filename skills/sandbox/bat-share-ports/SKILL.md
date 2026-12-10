---
name: bat-share-ports
description: Share something running in this båt sandbox (a dev server, API, Storybook, Jupyter, a webhook receiver) through an HTTPS preview URL, privately or publicly. Use when the user wants to see, open, demo, test on their phone or share an app or port, or asks for a link or URL to something you started.
---

# Sharing ports from this sandbox

Any port in this sandbox can be reached at `https://$BAT_SANDBOX_ID-<port>.$BAT_PREVIEW_DOMAIN`, with HTTPS and WebSockets, once it is shared.

## Recipe

1. Start the server so it outlives this command, for example in tmux:

   ```sh
   tmux new -d -s web 'cd ~/app && pnpm dev --port 3000'
   ```

   It may listen on `127.0.0.1`, `0.0.0.0` or `::`; all work.

2. Check it answers locally: `curl -sSI http://127.0.0.1:3000`.

3. Share it and give the user the printed URL exactly as printed:

   ```sh
   expose 3000            # private: a signed link, valid 7 days, that only people given it can open
   expose 3000 --public   # public: the plain URL, open to anyone who has it
   ```

Private is the default. Use `--public` only when the user asks for a link anyone can open, for webhooks from outside services, or for a device that cannot keep a cookie. Running `expose` again for the same port switches it between private and public and prints a fresh link.

## Other ways the user can open ports

- When you write a link like `http://localhost:3000/settings` in your reply, the dashboard turns it into a link that opens that port and path through a private preview. On the dashboard, plain localhost links are fine.
- The **Ports** tab, `$BAT_URL/sandboxes/$BAT_SANDBOX_NAME?tab=ports`, lists the ports that are listening and shared, opens them, switches them between private and public, and stops sharing. There is no command to stop sharing from inside the sandbox, so point the user there.
- Chrome on this sandbox's desktop opens `http://localhost:<port>` directly, without sharing anything.

## Dev servers that check the Host header

Preview requests arrive with the host `<id>-<port>.$BAT_PREVIEW_DOMAIN`. Some dev servers reject unknown hosts ("Blocked request", "Invalid Host header"):

- Vite and Rails already allow it: the sandbox sets `__VITE_ADDITIONAL_SERVER_ALLOWED_HOSTS` and `RAILS_DEVELOPMENT_HOSTS`.
- webpack-dev-server: `allowedHosts: 'all'`, or `--allowed-hosts all`.
- Next.js 15+: add `allowedDevOrigins: ['*.' + process.env.BAT_PREVIEW_DOMAIN]` to `next.config` so HMR and dev assets load.
- Django: add `'.' + os.environ['BAT_PREVIEW_DOMAIN']` to `ALLOWED_HOSTS` and the `https://` origin to `CSRF_TRUSTED_ORIGINS`.
- Angular: `ng serve --host 0.0.0.0 --allowed-hosts`. Others: look for an "allowed hosts" option.

If the app builds absolute URLs (OAuth callbacks, emails, CORS), set its base URL to the preview URL without the `?_bat=` part.

## When the link does not work

- "Nothing is listening" (502): the server is not running or is on another port. Check `ss -ltnp`.
- "Port not shared" (404): run `expose <port>`.
- "Private preview" (401): the link lost its signed part (`?_bat=…`). Send the whole URL `expose` printed.
- "Link expired" (403): private links last 7 days. Run `expose <port>` again for a fresh one.
- It works in the sandbox but assets or HMR fail through the preview: see the Host header section, and make sure the app does not hard-code `localhost` URLs.
