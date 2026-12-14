---
name: ent-preview-apps
description: Run a web app or API inside an Ent sandbox and share it through an HTTPS preview URL. Use when the user wants to see, demo, test or share something running in a sandbox (dev servers, Storybook, Jupyter, APIs, webhooks).
---

# Previewing apps from a sandbox

Every sandbox port can be published at `https://<sandbox-id>-<port>.<bat-domain>`.

1. Start the server in the background. It must listen on `0.0.0.0` or `127.0.0.1`; both work.

   ```sh
   ent exec my-app --cwd app -- 'tmux new -d -s dev "pnpm dev --host 0.0.0.0 --port 3000"'
   ```

2. Publish the port:

   ```sh
   ent host my-app 3000            # private: signed link valid 7 days
   ent host my-app 3000 --public   # anyone with the URL
   ```

   Inside the sandbox, `expose 3000` does the same and prints the URL.

3. Check that it responds: `curl -sI <url>`. If the page says "Nothing is listening", look at the server logs with `ent exec my-app -- tmux capture-pane -pt dev`.

## Notes

- Private links set a cookie for that host on first visit, so you can share the link with one person.
- WebSockets and HMR work through the preview URL.
- Some frameworks block unknown hosts. Allow the preview host, e.g. Vite `server.allowedHosts: true`, Next.js works as is, Django `ALLOWED_HOSTS`.
- To reach a port from the user's machine without publishing it, use `ent forward my-app 5432`.
- Stop publishing with `ent unhost my-app 3000`.
