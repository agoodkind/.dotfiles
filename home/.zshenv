zmodload zsh/datetime
START_TIME=$EPOCHREALTIME

# Single source of truth for agent and interactive-session detection.
# 1 = real human interactive TTY session; 0 = agent CLI or non-TTY shell.
# Agents detected: CLAUDECODE (Claude Code), CURSOR_AGENT (Cursor),
# CODEX_CI (OpenAI Codex), GEMINI_CLI (Gemini CLI).
typeset -gi DOTFILES_AGENT_SHELL=0 DOTFILES_INTERACTIVE=0
typeset -ga DOTFILES_AGENT_ENV_VARS=(
    CLAUDECODE
    CURSOR_AGENT
    CODEX_CI
    GEMINI_CLI
)

for DOTFILES_AGENT_ENV_VAR in "${DOTFILES_AGENT_ENV_VARS[@]}"; do
    if [[ -n "${(P)DOTFILES_AGENT_ENV_VAR}" ]]; then
        DOTFILES_AGENT_SHELL=1
        break
    fi
done
unset DOTFILES_AGENT_ENV_VAR DOTFILES_AGENT_ENV_VARS

if [[ -o interactive && -t 0 && "$DOTFILES_AGENT_SHELL" -eq 0 ]]; then
    DOTFILES_INTERACTIVE=1
fi
export DOTFILES_AGENT_SHELL
export DOTFILES_INTERACTIVE

# Agent tool shells inherit HTTP(S)_PROXY/ALL_PROXY from the clyde-wrapped parent
# CLI: the codex()/claude() wrappers in zshrc/incl.zsh set those vars as a
# one-shot prefix so the CLI's own egress is captured by the clyde MITM proxy.
# The vars then live in the CLI process env and every shell the agent spawns
# inherits them, so an unrelated curl/speedtest/network probe silently routes
# through the proxy. The parent CLI is a Node/Rust binary that never sources this
# file, so clearing the vars here scrubs only the agent's subprocess shells and
# leaves the CLI's own capture intact. CA-trust vars are left alone since they
# only add a trusted root and never reroute traffic.
if [[ "$DOTFILES_AGENT_SHELL" -eq 1 ]]; then
    unset HTTP_PROXY HTTPS_PROXY ALL_PROXY http_proxy https_proxy all_proxy
fi

function dotfiles_apply_paste_safe_shell_options() {
    # GLOB with NO_NOMATCH matches bash: a pattern that matches files expands,
    # and a pattern that matches no file is passed to the command unchanged.
    setopt GLOB
    setopt NO_NOMATCH
    unsetopt BANG_HIST
    unsetopt HISTSUBSTPATTERN
}

function dotfiles_apply_agent_shell_options() {
    dotfiles_apply_paste_safe_shell_options
}

# Agent compatibility: apply bash-compatible glob and history options in agent shells.
# Non-interactive shells can apply this here. Interactive agent shells apply it
# from .zshrc after startup code has had normal zsh glob behavior. Human
# interactive shells apply the same paste-safe options at the end of .zshrc.
if [[ "$DOTFILES_AGENT_SHELL" -eq 1 ]]; then
    if [[ ! -o interactive ]]; then
        dotfiles_apply_agent_shell_options
    fi
fi

# On-demand zprof: `zsh_profile` touches ~/.zsh_profile_next to arm.
# .zshenv loads zprof here (earliest user file); perf.zsh has a fallback.
typeset -gi _ZPROF_ARMED=0 _ZPROF_LOADED=0
if [[ -f ~/.zsh_profile_next ]]; then
    _ZPROF_ARMED=1
    rm -f ~/.zsh_profile_next
    zmodload zsh/zprof 2>/dev/null && _ZPROF_LOADED=1
fi

# Unified perf tree: all callsites push depth:label:ms[:tag] entries.
# lib/tree.zsh renders the array as a tree; perf.zsh is a thin consumer.
typeset -ga _PERF_TREE=()
typeset -gF _PERF_LAP=$EPOCHREALTIME

# Delta-based probe: computes ms since last probe, pushes into _PERF_TREE.
# Callsites in /etc/zprofile, ~/.zprofile, /etc/zshrc use this.
function _perf_push() {
    local push_depth=$1 push_label=$2 push_tag=${3:-}
    local push_now=$EPOCHREALTIME
    local push_ms=$(( (push_now - _PERF_LAP) * 1000 ))
    _PERF_TREE+=("${push_depth}:${push_label}:${push_ms}${push_tag:+:${push_tag}}")
    _PERF_LAP=$push_now
}

# Bypass /etc/zshrc locale fork: LC_CTYPE is always UTF-8 on modern macOS.
# setopt COMBINING_CHARS here; /etc/zshrc checks _LOCALE_DONE and skips the fork.
typeset -gi _LOCALE_DONE=1
setopt COMBINING_CHARS

# Unshadow /usr/bin/log. /etc/zshrc does this only for interactive shells.
disable log

# Keep the path_helper order and include directories that the parent added.
typeset -gi _PATH_HELPER_DONE=0
_path_cache="${HOME}/.cache/zsh_startup/path_cache.zsh"
if [[ -f "$_path_cache" && "$_path_cache" -nt /etc/paths.d ]]; then
    _inherited_path=("${path[@]}")
    source "$_path_cache"
    path+=("${_inherited_path[@]}")
    path=("${(@u)path}")
    unset _inherited_path
    _PATH_HELPER_DONE=1
fi
unset _path_cache

export PATH="$HOME/.local/bin:$HOME/.local/bin/scripts:$HOME/.cache/dots/bin:$PATH"

# mise-managed tool shims (resolve per-project versions from mise.toml)
export PATH="$HOME/.local/share/mise/shims:$PATH"

# swift-mk sends xcodebuild and swift build compile caching to this socket when
# the file exists. The io.goodkind.gha-mac-broker.cas-proxy LaunchAgent creates
# it and forwards each request to the MacBook Air's gha-mac-broker CAS.
export SWIFT_MK_CAS_REMOTE_SERVICE_PATH="$HOME/Library/Caches/gha-mac-broker/cas-proxy.sock"

if [[ -r "$HOME/.config/clyde/secrets/adapter-token" ]]; then
    export CODEX_CLYDE_API_KEY="$(<"$HOME/.config/clyde/secrets/adapter-token")"
fi

if [[ -f "$HOME/.zshenv.local" ]]; then
    source "$HOME/.zshenv.local"
fi

if [[ -f "$HOME/.cargo/env" ]]; then
    source "$HOME/.cargo/env"
fi

# .zshenv self-time: everything between START_TIME and now
typeset -gA _PROFILE_TIMES
_PROFILE_TIMES[_zshenv_self]=$(( (EPOCHREALTIME - START_TIME) * 1000 ))

# Anchor: reset lap so the next _perf_push captures the .zshenv→/etc/zprofile gap
_PERF_LAP=$EPOCHREALTIME

# Capture system snapshot at startup for diagnosing pre-zshrc slowness.
# Runs in a subshell so it never blocks the shell startup path.
# Outer { } 2>/dev/null suppresses nice(5) and mkdir errors in sandboxed envs.
#
# The gate below must stay identical to the one in _write_startup_log
# (zshrc/core/perf.zsh), which is the only code that reads this file and deletes
# it. A shell that writes a snapshot the consumer will never look at leaves it
# behind forever, so any drift between the two tests leaks one file per shell.
if [[ -t 1 || "${ZSH_PERF:-}" == "1" ]]; then
    {
        (
            snap_file="${HOME}/.cache/zsh_startup/.syssnap_$$"
            mkdir -p "${HOME}/.cache/zsh_startup"
            {
                printf "# syssnap pid=%d time=%s\n" "$$" "$(date '+%Y-%m-%d %H:%M:%S.%3N %Z')"
                printf "\n## top CPU processes\n"
                ps -Ao pid,pcpu,pmem,comm -r 2>/dev/null | head -15
                printf "\n## load average\n"
                sysctl -n vm.loadavg 2>/dev/null || uptime
                printf "\n## disk activity (iostat)\n"
                iostat -d disk0 2>/dev/null | head -6
                printf "\n## path_helper entries\n"
                ls /etc/paths.d/ 2>/dev/null
                printf "\n## TERM_PROGRAM=%s\n" "${TERM_PROGRAM:-unset}"
            } > "$snap_file" 2>/dev/null
        ) &!
    } 2>/dev/null
fi
