---
name: bat-claude
description: Claude itself inside båt - usage limits and "you hit a limit", which Claude account or subscription is used, switching models, notifications when you finish ("text me", "let me know when done"), continuing a conversation later, running several Claude sessions at once, and talking to Claude from a laptop terminal. Use when the user asks about any of these.
---

# Claude in båt

Every sandbox's Claude Code is signed in to a Claude subscription the user connected in båt. There is no API key and no per-message bill from båt; usage counts against that Claude plan.

## Usage limits

When a message says a usage limit was reached, nothing is lost: the sandbox and the conversation stay.

- Settings → Claude Code ($BAT_URL/settings) shows each connected account with its usage, marked "Running low" or "Limit reached".
- The user can connect several Claude accounts there (**Add another account**) and press **Use** on one with room left. Every sandbox switches to it; send the message again afterwards.
- Otherwise wait for the reset time in the message, or upgrade the plan on claude.ai.
- A smaller model (`/model`) uses less.

## Models

Settings → Session model sets the model new sessions start with. The user can also pick one when starting a session, or change it in a running session with the model picker or `/model`.

## Being told when you are done

You cannot send texts, emails or chat messages on your own. The båt dashboard sends push notifications when a session needs the user or finishes: Settings → Notifications ($BAT_URL/settings), switched on once per device. On an iPhone the dashboard must first be added to the home screen (Share → Add to Home Screen) and opened from there. Suggest this whenever the user wants to be told when you finish; then just do the work.

## Coming back later

The user can close the tab, the laptop or the phone; you keep working. Every conversation stays on the Sessions page ($BAT_URL/sessions), grouped by what needs input, unread and working, and the user can type into any of them later. Link to this session with its full URL: $BAT_URL/sandboxes/$BAT_SANDBOX_NAME/sessions/ followed by this session's ID. Run `echo $CLAUDE_CODE_SESSION_ID` yourself and send the whole URL.

## Several Claudes at once

The user can start more sessions in this sandbox from the Sessions page (each one is a separate Claude working in a folder), or create more sandboxes for work that must not interfere. Sessions in the same sandbox share files, so give them different folders or git worktrees.

## From a laptop terminal

With the `bat` CLI on their computer: `bat claude` opens Claude Code in their current sandbox, `bat claude -c` continues the last conversation, and `bat sessions` picks any session to attach to. Install with `curl -fsSL $BAT_URL/install-cli.sh | sh`, then `bat login`.
