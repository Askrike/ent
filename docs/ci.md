# CI and releases

ent does not use GitHub Actions. An ent routine with a GitHub trigger on this repository (pushes to main, pull requests and tags) starts the CI sandbox for each event, and the sandbox stops again once the run is over. It does everything:

| When | What runs | Result |
|---|---|---|
| a new commit on main or on a pull request branch of this repository | `ci/check.sh` | the `ent-ci` commit status, with a link to the log |
| main's newest commit passes | `ci/build.sh` | the rolling [`edge` release](https://github.com/Askrike/ent/releases/tag/edge): every binary, the dashboard, the desktop apps and a signed `manifest.json` |
| that commit changed `apps/desktop` | the same build | the rolling [`desktop` release](https://github.com/Askrike/ent/releases/tag/desktop) the desktop app updates from |
| a `v*` tag is pushed and its commit passes | `ci/build.sh v1.2.3` | the release `v1.2.3`, which `ent server update` and `install.sh` install, and the `ghcr.io/askrike/ent` image when the sandbox has a registry token |

Pull requests from forks are not run, since the CI sandbox holds the release signing key. The checks are the same ones a developer runs: `ci/check.sh` from a checkout runs vet, govulncheck, the Go tests, the firewall namespace test (with sudo), `nix flake check` (the Nix package and the NixOS worker module), the dashboard's install, audit and typecheck, and the desktop app's tests.

## Following edge

A server that should run every green commit of main updates itself:

```sh
sudo ent server update --channel edge --public-key <edge public key> --install-timer 5m
```

The public key is in the notes of the `edge` release. See [Updating a plain Linux server](self-hosting.md#updating-a-plain-linux-server).

## Running your own

The runner that a CI run executes is a one-shot shell script around these two scripts, `gh` and `git`; make a routine with `ent routine create ci --github <owner>/<repo> --on push,pull_request,tag --branch main --sandbox <sandbox> --prompt '…'` that runs it. Any ent sandbox with Go, Nix, Node with pnpm, Rust with the `x86_64-pc-windows-gnu` target, `mingw-w64` and the desktop app's build packages (see `apps/desktop/README.md`) can run them.
