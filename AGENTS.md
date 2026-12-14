# [AGENTS.md](http://AGENTS.md)

Instructions for AI agents (Cursor, Claude Code, Codex) working in this repository.

## Overview

Cross-platform dotfiles repository deployed on macOS and Ubuntu. Everything is
symlinked from `~/.dotfiles` into `$HOME` by `sync.sh`. The shell is **zsh**;
bootstrap entry points are thin **bash** wrappers, and background maintenance
is handled by the Go-based `dots` binary.

## Startup Flow

1. **`.zshenv`** is the earliest user file, and it starts timing, sets up
   the perf tree, and bypasses the `/etc/zshrc` locale fork and the
   `/etc/zprofile` path_helper by caching their output.
2. **`.zshrc`** sets `DOTDOTFILES`, sources `zshrc/incl.zsh`, and then
   applies theme, PATH, and aliases.
3. **`zshrc/incl.zsh`** sources perf, plugins (zinit turbo), utils,
   commands, and integrations, then launches `dots dispatch`
   asynchronously via `_async`, and finally displays queued notifications
   from the previous session.

### Performance Constraints

- **zshrc load**: target < 20ms
- **Time-to-interactive-prompt**: target < 40ms
- The perf tree records timing for every `_source` / `_async` call. Use
`zsh_perf` or `dots perf` to inspect the latest startup log.
- **3-tier plugin loading**: `plugins.zsh` loads tier 1 on the first keystroke
and schedules tiers 2 and 3 with `sched` after it.
- File caching (PATH, prefer aliases, dircolors) keeps startup fast.

## Background Dispatch

Interactive Zsh sessions start `dots dispatch` in the background. Dispatch
checks the catalog and worker requests before starting any worker. An empty
worker list or a list with every worker disabled skips background work.

Dispatch uses an exclusive file lock to prevent overlapping runs. Zsh checks
the lock and the updater status before showing a sync or maintenance banner.
Dispatch waits for all workers and reports their failures together.


| Worker                  | Purpose                                     |
| ----------------------- | ------------------------------------------- |
| `updater`               | Pull dotfiles and run weekly jobs           |
| `prefer-cache-rebuild`  | Rebuild prefer-alias cache if stale         |
| `path-cache-rebuild`    | Rebuild path_helper cache (macOS)           |
| `zwc-recompile`         | Recompile .zwc files for stale .zsh files   |
| `ssh-key-load-mac`      | Load ed25519 key into macOS keychain        |

## Updater

If the current source fails to build, the launcher can use a previously
built version of `dots` that supports checkout recovery. It acquires the sync
lock, checks that the updater is enabled, and attempts one fast-forward.
Only a successful rebuild starts the requested workers.

1. Acquire the sync lock before checking for repository changes. If another sync owns the lock, skip the update and leave the weekly deadline unchanged.
2. Fast-forward the checkout without stashing local files. Git stops the update if an incoming file would overwrite local work.
3. Run extensive sync when maintenance is due, even if the repository also changed. Otherwise run quick sync when the checkout differs from the last successfully applied commit, when sync has not recorded a commit yet, or when Zinit is missing.
4. For an unapplied revision, run the checkout's bootstrap under the existing sync lock. The new process reads the updated catalog and skips a second Git fetch.
5. Record the revision only after sync succeeds and Git still reports the same commit. Only a successful online extensive sync updates the weekly deadline.

## Zinit

Sync installs a standalone Git checkout of Zinit outside the dotfiles repository. Zinit tracks upstream `main`. Standard sync migrates the previous archive installation after validating a staged checkout and saves the original as a sibling backup.

Quick sync installs Zinit only when missing. Extensive sync runs `zinit update --all` once for Zinit and its plugins. Interactive shells load the existing installation.

## Notification System

**File**: `~/.cache/dotfiles/notifications`

**Format**: `timestamp|level|logfile|runid|message` (one notification per line)

The message is the final field and may itself contain `|`.

- `level`: `success`, `info`, `warn`, `error`
- `logfile`: path to the log file that produced this notification (may be empty)
- `runid`: optional background run identifier (may be empty)
- `message`: human-readable text (may contain `|` characters)

`telemetry.Notify` queues one error for a failed dispatch. If bootstrap
fails before dispatch can queue a notice, Zsh saves the diagnostics and
queues the error. The next interactive shell displays each notice with
its log path and removes the entries it read.

## Logging System

- Dispatch writes `dispatch.log` in the dotfiles cache directory under `XDG_CACHE_HOME` or the default `~/.cache`.
- `dots` command logs default to `~/.cache/dotfiles/dots.log`
unless `DOTFILES_LOG` is set.
- Startup performance logs are written to `~/.cache/zsh_startup/*.json` and
inspected via `zsh_perf` / `dots perf`.
- One list in the telemetry package lists every log the binary appends to.
Maintenance reads that list and covers every log an entry point opens.

### Log and Cache Maintenance

Two sync steps stop the log and startup cache directories growing without
limit. Writing a log remains a plain append and leaves the logging path unchanged.

"Rotating logs" renames an oversized log aside and starts a fresh one. It
skips any log the running process still has open. A skipped log rotates on
the next sync that does not hold it.

Dispatch keeps its log open until every worker finishes. Sync skips that log
during background updates, including when bootstrap starts a new process.

"Pruning startup logs" deletes abandoned shell snapshots and caps how many
startup logs are kept.

`.zshenv` writes one snapshot per shell. Only `_write_startup_log` reads a
snapshot and deletes it. Both are gated on the same test, and the two tests
must stay identical. A shell that writes a snapshot no reader consumes leaks
that file.

### Manual `sync.sh` Runs

`sync.sh` is a thin wrapper around `dots sync`, so interactive sync
output comes from the Go command directly rather than shell-side tee helpers.

### Syncing from a Linked Worktree

`dots sync` always runs the normal sync pipeline in dry-run mode from a linked
git worktree. It exits successfully. Each pipeline step logs
`dry-run: no changes applied`. The output prints the path of the main checkout
that can apply changes.

The background updater uses the same path. It skips repository updates. It
skips weekly maintenance. It runs the sync dry run. It queues an informational
notice for the next shell.

A linked worktree can never apply a sync. Run sync from the main checkout to
rewrite `$HOME`.

The same layout check tells the git hooks step where the shared git directory
is. A worktree's `.git` is a file rather than a directory.

## Work vs. Personal Separation

- `WORK_DIR_PATH` env var (set in `~/.overrides.local`) signals a work laptop.
- Work laptops skip authorized_keys updates.
- `.githooks/pre-commit` blocks committing proprietary patterns. Override
patterns live in `.githooks/deny-patterns.local` (gitignored).
- `.zshrc.local` and `~/.overrides.local` hold machine-specific config
(both gitignored).

## Shell Compatibility

- Target shells: **zsh** (primary, interactive), **bash** (bootstrap wrappers).
- All `bash/` scripts use `#!/usr/bin/env bash`.
- Avoid bashisms in code that might be sourced from zsh and vice versa.
- Use `$EPOCHSECONDS` for timestamps in zsh, `date +%s` in bash. Prefer
builtins over `gdate`/`gstat` for cross-platform safety.
- macOS ships BSD `stat`/`date`; Linux ships GNU. The codebase avoids
platform-specific flags by using `awk strftime` for date formatting and
portable find/test expressions.

## Command entry points

Keep the executable entry point thin. Define commands, flags, and argument
checks with Cobra in the CLI package. Pass typed options to the packages
that perform the work. Validate arguments before creating files or starting
background work.

## Common Commands


| Command                         | Purpose                                                                             |
| ------------------------------- | ----------------------------------------------------------------------------------- |
| `./sync.sh` | Apply configuration and install missing dependencies. |
| `./sync.sh --quick --skip-git` | Apply configuration and refresh caches without pulling repository changes or upgrading packages. |
| `./sync.sh --extensive` | Run standard sync, upgrade packages and plugins, and clean up managed state. |
| `make -C dots build` | Run the `dots` build and quality checks (also invoked by root `make build`). |
| `zsh_perf`                      | Inspect the latest startup performance log                                          |
| `dots perf history`      | Show startup performance history                                                    |


### Agent worktree placement

Agents can edit and commit directly on the default branch in `~/.dotfiles`.
In every Git repository, the global Git hook refuses a worktree of that repository
inside one of its own checkouts, including worktrees in `.claude`.

When creating a git worktree for isolated work, prefer a path-based directory
under `~/.worktrees`. Encode the repository root absolute path in a
path-safe form: replace every non-alphanumeric character with `-`, collapse
runs of `-`, then place the result under `~/.worktrees/` (for example
`/Users/agoodkind/.dotfiles` becomes
`~/.worktrees/-Users-agoodkind-dotfiles`). Add a branch subdirectory when
multiple worktrees from the same repository are needed.

## Smoke Testing zsh Startup

To accurately test that zsh loads without errors on a remote host, allocate a real PTY,
force interactive and login mode, and unset Cursor/VSCode env vars that affect MOTD and
terminal detection logic:

```bash
ssh -t <host> 'env -u TERM_PROGRAM -u VSCODE_INJECTION -u VSCODE_SHELL_INTEGRATION \
  zsh -i -l -c "echo ok" 2>&1'
```

- `-t`: forces PTY allocation so zsh behaves as it would in a real terminal session.
- `-i`: interactive mode (loads `.zshrc`).
- `-l`: login mode (also sources `.zprofile` and `.zshenv`).
- `env -u ...`: strips Cursor/VSCode injected variables that alter MOTD and terminal
detection (e.g. `TERM_PROGRAM=vscode` suppresses MOTD on some paths).
- Running just `zsh -c` without `-i` skips `.zshrc` entirely. Omitting `-t` does
not allocate a TTY, which can suppress prompts and alter plugin behavior.

## Smoke Testing Shell Changes

After modifying zsh startup files, test with a real interactive login shell. The
correct invocation is `ssh -t <host> 'TERM_PROGRAM= zsh -i -l -c "echo ok"'`:

- `-t` allocates a PTY (required; without it zsh may skip interactive paths).
- `-i -l` makes zsh interactive and login, sourcing `.zshenv`, `.zprofile`, and
`.zshrc` in the same order a real terminal session would.
- `TERM_PROGRAM=` unsets the VSCode/Cursor env var so IDE-specific branches
(MOTD suppression, editor detection) do not skew the result.

This only works when run from a real terminal (Ghostty, Terminal.app). When run
from Cursor's shell, stdin is not a TTY so `-t` has no effect and ssh falls back
to no-PTY mode. In that case the test is still useful for catching errors but
does not fully replicate a login session.

## Rules for Changes

1. **Performance**: Keep `.zshrc` load under 20ms. Profile with `zsh_perf`
  after changes. Use `_async` for anything that can wait.
2. **No secrets**: Never commit keys, tokens, or work-specific paths.
  Use `~/.overrides.local` or env vars.
3. **Test on both platforms** after changing `.zshenv` or Go sync/dispatch logic.
  Use platform guards for macOS/Linux-specific code.
4. **Logging**: Route new background work through the existing Go telemetry
  logger and notification flow. Do not reintroduce bespoke shell log helpers.
5. **Notifications**: Use `telemetry.Notify` for background messages and include the log path.
6. **Bash version on macOS**: macOS ships bash 3.2 and non-login SSH sessions
  lack `/usr/local/bin` in PATH, breaking any bash 4+ feature. The fix is:
  - For any new top-level entry point script: source `bash/core/init.bash` as
  the first line. It normalizes PATH on macOS (propagates to all child
  processes via export), then re-execs into bash 4+ if needed. No per-script
  guards or `"$BASH"` propagation required in downstream scripts.
  - New entry point pattern:
    ```bash
    DOTDOTFILES="${DOTDOTFILES:-$HOME/.dotfiles}"
    source "$DOTDOTFILES/bash/core/init.bash"
    ```
7. **Fresh-host bootstrap**: Bootstrap entrypoints must work on a fresh macOS
   or Debian/Ubuntu host before optional tools are installed. Do not require
   `rg`, system `go`, `shfmt`, `ast-grep`, Rust tools, Go-installed tools, or
   catalog-installed binaries in code that runs before package provisioning
   finishes.
8. **Writing style**: All prose in dotfiles documentation must follow
   agent-gate's `no-fused-thoughts` rule. Each sentence needs a concrete
   subject, a concrete verb, and enough context to read aloud without
   reconstructing omitted meaning. Each sentence must add one complete idea
   in the same direction as the prior sentence. Sentence length does not
   determine correctness. Use explicit connectors between related clauses.
   Rewrite short fragments and unfinished thoughts as complete sentences.
   Agent-gate blocks typographic dash characters in prose.
9. Verify that changes pass `make build` in `dots` by running
   `make -C dots build` or `make build` from the repository root. Run other
   Go quality targets directly through [dots/Makefile](dots/Makefile), because
   the root [Makefile](Makefile) blocks `make check` and `make build-check`.
