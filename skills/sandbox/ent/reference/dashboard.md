# The dashboard

The dashboard is at $ENT_URL. It works on phones and installs as an app (on iPhone: Safari → Share → Add to Home Screen). Give users full URLs like the ones below, never paths or variables.

## Pages

| Page | URL | What is there |
|---|---|---|
| Sandboxes | $ENT_URL/sandboxes | every sandbox of the user with its state, and under Shared with you the sandboxes other people shared with them (owner and Can view or Can use on each); New sandbox (name, size or custom size, repositories to clone, template to start from, tools) |
| A sandbox | $ENT_URL/sandboxes/$ENT_SANDBOX_NAME | tabs Overview, Terminal, Desktop, Ports, Memory, and its sessions |
| Overview | (default tab) | worker (with Move for a stopped sandbox), size, repositories, template or sandbox it came from, live CPU and memory charts (1h, 6h, 24h) and disk, connect snippets for the CLI, Tools switches; actions Share (people on the server who can view or use it), Stop or Start, Restart, Fork, Save as template, Rename, Delete. On a sandbox shared with the user, a notice names the owner and the access, only what that access allows is shown, and Leave gives it up |
| Terminal | $ENT_URL/sandboxes/$ENT_SANDBOX_NAME?tab=terminal | a shell as `user`, with an extra keys row on phones |
| Desktop | $ENT_URL/sandboxes/$ENT_SANDBOX_NAME?tab=desktop | the live screen, which the user can click and type on |
| Ports | $ENT_URL/sandboxes/$ENT_SANDBOX_NAME?tab=ports | ports that are listening and ports that are shared; share, open, switch private or public, stop sharing (`previews.md`) |
| Memory | $ENT_URL/sandboxes/$ENT_SANDBOX_NAME?tab=memory | what Claude Code reads at the start of a session in this sandbox: memories Claude saved (`~/.claude/projects/<project>/memory/*.md`, grouped by the folder Claude started in, with type and description) and CLAUDE.md files (ent's `/etc/claude-code/CLAUDE.md`, `~/.claude/CLAUDE.md`, and each project's CLAUDE.md, `.claude/CLAUDE.md`, CLAUDE.local.md and parent folders); searchable; a Delete button on each saved memory removes the file and its MEMORY.md line (CLAUDE.md files and the index are not deletable there); only while the sandbox runs. To change a memory, edit the file |
| Sessions | $ENT_URL/sessions | every Claude session in every sandbox, grouped as needs input, unread, working, today; start a new session |
| A session | $ENT_URL/sandboxes/$ENT_SANDBOX_NAME/sessions/<session-id> | the live transcript and a message box |
| Templates | $ENT_URL/templates | saved templates and their versions |
| Routines | $ENT_URL/routines | routines (things Claude does on a schedule, once, or when a link is called), each with its schedule in words, where it runs, the next run, the last result and an Active switch; routines Claude suggested sit on top with Add and Dismiss; Pause all routines and Stop every run now are in the ⋯ menu, and a Stop link shows while routine runs are in progress. New routine asks What should Claude do?, When (with at), Where and Name, with everything else under Advanced. Each routine's page at $ENT_URL/routines/<name> has the Active switch, Run now, ⋯ (Duplicate, Delete), the same form, the last 20 runs with Claude's summaries, and for a link trigger a folded "Call it from GitHub Actions or a script" section (`automation.md`) |
| Settings | $ENT_URL/settings | tabs Account, GitHub, Claude Code, Notifications, Session model, ent in sandboxes, Git identity, Environment, API tokens; beside it the Password manager and Apps pages ($ENT_URL/settings/apps: connect and disconnect third-party apps; admins turn apps on and set them up in Admin → Apps, $ENT_URL/admin/apps, see `accounts.md`); admins also see Workers and Users |

## Sessions

- **Starting one**: from the Sessions page or a sandbox, choose the sandbox, a folder, a model (Fable 5.2, Opus 5.5, Sonnet 5.5 or Haiku 5.5) and the model its subagents use (such as Fable driving with Opus subagents), write a prompt, and optionally attach files.
- **The transcript** streams live, with tool calls and images. Links to `http://localhost:<port>` open that port through a private preview, links to other sessions show as chips with their title and status, and file links from `share` show as cards with the name, size, a thumbnail for images and a Download button.
- **The message box** sends to Claude at any time. A message sent while Claude is idle goes straight into the transcript, faint with "Sending…" until Claude has it. A message sent while Claude works waits in the Up next tray above the message box, with a tag when it came from somewhere else (CLI, API, routine, Slack, terminal). The tray header says when it goes ("Sends when Claude finishes", or the real reason such as a question or permission prompt Claude waits on). When the turn ends, everything people queued goes to Claude as one turn, in order. Each item has Edit (puts the text back in the message box and takes it out of the tray) and Remove (×); once Claude has a message it can no longer be edited ("Claude already has it"). "Interrupt and send" in the tray header stops the turn that was running when you pressed it and sends the whole tray as one turn; if that turn already ended, it just sends. Ctrl+Enter (⌘↵ on a Mac) does the same with the typed message. Messages other Claude sessions send never show in Up next; they appear in the transcript when Claude reads them. A message that could not be sent shows "Not sent" with Retry and Edit; one not delivered within 24 hours expires visibly the same way (a one-time routine message expires after its deliver-within window, 2 hours by default). Messages from routines show the label "from routine · <name>", reminders "from reminder", and messages another Claude session sent with SendMessage "from session · <its title>". The session header shows a quiet "1 routine · 1 reminder" link when routines or reminders target or came from the session. It has a model picker and an attach button (paperclip): files and images can be picked, pasted or dropped, and phones can take a photo. Each file can be up to 50 MB and lands in `~/.ent/uploads/<folder>/<name>`; its path goes into the message.
- **The header** has Terminal (a shell docked under the transcript, Ctrl+`), Desktop, Resume in terminal (`ent sessions -s <sandbox> <id>` from the user's computer), Share (a live read-only link to the conversation, either for anyone who can sign in to this ent or for anyone with the link and no account; it can be turned off), Archive, and for archived sessions Restore and Delete.
- Sessions keep running when nobody is watching, and stay listed until archived or deleted. Archiving stops Claude and cancels the messages still queued for the session.
- **Sub-sessions**: a session started by another session is listed under it, in the sidebar inbox and on the Sessions page: a parent with sub-sessions shows "+N" on the right, and clicking "+N" unfolds them, and its page says "Started by" with a link to the parent; the parent's page links to every session it started. ent records the parent when Claude runs `ent claude`, `ent sessions start` or the MCP `start_session` tool (from `$CLAUDE_CODE_SESSION_ID` and `$ENT_SANDBOX_ID`), when it runs `claude` directly from its shell, when the new session starts in the parent's scratchpad folder, or when `POST /api/v1/sandboxes/<sandbox>/sessions` gets `"parent": {"sandboxId": "...", "sessionId": "..."}`. In the inbox, a sub-session only adds to the count when it needs input; its new replies are left to the session that started it.

## Files

`share <file>` in the sandbox prints `$ENT_URL/files/<token>/<name>`. That one link works everywhere:

- In a session transcript it becomes a file card. Clicking the card opens the file's page; the download button saves the file.
- Opened in any browser, signed in or not, it shows a page with a preview (images, video, audio, and the first 64 KB of text files), a Download button, Copy link, and the `curl` command.
- From a terminal on any computer, `curl -fLOJ <link>` saves the file under its own name, and `curl -C -` resumes. Without `-J` curl names it after the URL, so spaces show up as `%20`.

The file is read from the sandbox each time someone downloads it, as the `user` account, so it must stay where it is, and later edits show up in the download. The link stops working after 7 days, when the sandbox is deleted, and while the sandbox is stopped (the page then says so). Anyone holding the link can download the file, so treat it like the file itself. Only regular files can be shared: archive a folder first with `tar czf name.tar.gz -C <parent> name`. There is no size limit, and there is no way to revoke a single link besides moving or deleting the file.

## Notifications

Settings → Notifications switches on push notifications for the device being used. They arrive when a session needs the user or finishes. On an iPhone the dashboard must be installed to the home screen and opened from there first. There are no text messages or emails.

## What the dashboard cannot do

It has no file browser (files leave the sandbox through `share` links), and it cannot resize a sandbox or restore a backup (restoring is `ent restore <file>`; **Download backup** on a stopped sandbox's Overview saves one). Only a sandbox's owner (or an admin) can let another user into it, with Share.
