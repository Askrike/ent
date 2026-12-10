---
name: bat-github
description: GitHub in a båt sandbox - cloning, pushing, pull requests, and fixing "repository not found", "permission denied", 403 or missing organization repositories. Use when a git or gh command fails on authentication or access, when the user asks you to clone "my repo" or a company or organization repository, or asks how GitHub is connected.
---

# GitHub in a båt sandbox

The user connected GitHub once in båt. You never need a token, SSH key or password, and must not ask for one.

- `git` clones and pushes over HTTPS with short-lived tokens from båt's GitHub App. They cover the repositories the app is installed on and refresh themselves. SSH-style URLs (`git@github.com:…`) are rewritten to HTTPS.
- `gh` acts as the user (`gh auth status` shows who), so `gh pr create`, `gh issue`, `gh api` work on what they can reach.
- Commits use the user's name and email from Settings → Git identity.

## "Repository not found", 403, or an org's repos are missing

GitHub says "not found" for private repositories the token cannot see. Almost always the båt GitHub App is not installed on that account or organization, or not given that repository. Check first:

```sh
gh repo view OWNER/REPO --json name 2>&1 | head -1
git ls-remote https://github.com/OWNER/REPO.git 2>&1 | head -1
```

Then send the user to Settings → GitHub in the dashboard ($BAT_URL/settings):

- **Manage repositories**: give the app the missing repository (or all repositories) on their account.
- **Add organization**: install the app on a company organization. If they are not an owner there, GitHub sends the request to the org owners, who must approve it.
- **Refresh** after changing it on GitHub, then tell you to try again. Tokens can take a minute to pick up the change.

If the button is not there, the app may be private to whoever set up båt; their båt admin must make it public or install it on the organization.

## Other common snags

- Pushing to a repository the user cannot write to fails even with the app installed. Fork it with `gh repo fork` or push a branch to their own copy.
- Organizations with SSO or IP allow lists may block the app's tokens; the org owner has to allow it.
- `git push` rejected as "non-fast-forward": `git pull --rebase` first; never force-push a shared branch without asking.
- New repository: `gh repo create NAME --private --source . --push`.
