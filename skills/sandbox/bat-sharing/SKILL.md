---
name: bat-sharing
description: Share work from a båt sandbox with other people - coworkers, a friend, a client, a boss, "my mom". Use when the user asks whether someone else can see what you are doing, use this sandbox, follow the conversation, try the app, get a copy of the setup, or join båt.
---

# Sharing with other people

Pick by what the other person needs:

| They want to | Do this |
|---|---|
| Try the app or website you built | `expose <port>` for a private link, or `expose <port> --public` for anyone with the link (see `bat-share-ports`) |
| Have it online for good, without this sandbox | deploy it to a host: GitHub Pages, Cloudflare Pages or Netlify for static sites, or the user's own hosting |
| Read along with this conversation | **Share** on the session page (run `echo $CLAUDE_CODE_SESSION_ID` yourself and send the whole URL, $BAT_URL/sandboxes/$BAT_SANDBOX_NAME/sessions/<that ID>) makes a live, read-only link that works without a båt account. They can watch, not type. The user can revoke it there |
| Get the code | push it to GitHub and add them to the repository |
| Their own copy of this whole setup | templates belong to the person who saved them, so write the setup down (a README or script in the repository) and they build their own sandbox and template from it |
| Work in båt themselves | a båt admin invites them in Settings → Users. They sign in with GitHub and connect their own Claude subscription |

## Who can get into this sandbox

Sandboxes belong to one person. Other båt users cannot open this sandbox, its terminal, its screen or its sessions, except the båt admin, who can see every sandbox. There is no way to give a coworker control of this sandbox; share a session link, a preview link or the code instead.

Watching the screen together: the user can share their own screen in a video call while the Desktop tab is open.
