package zshstartup

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestZinitDeferredLoadersWorkWithNoGlob(t *testing.T) {
	repoRoot := repositoryRoot(t)
	homeDirectory := t.TempDir()
	pluginsDirectory := filepath.Join(homeDirectory, ".local", "share", "zinit", "plugins")

	plugins := []struct {
		directory string
		file      string
		body      string
	}{
		{
			directory: "zsh-users---zsh-autosuggestions",
			file:      "zsh-autosuggestions.plugin.zsh",
			body: `(( ! ${+ZSH_AUTOSUGGEST_ACCEPT_WIDGETS} )) && typeset -ga ZSH_AUTOSUGGEST_ACCEPT_WIDGETS=(forward-char end-of-line vi-forward-char vi-end-of-line vi-add-eol)
function _zsh_autosuggest_start() { :; }
function _zsh_autosuggest_bind_widgets() { :; }
`,
		},
		{
			directory: "zsh-users---zsh-syntax-highlighting",
			file:      "zsh-syntax-highlighting.plugin.zsh",
			body:      "function _dotfiles_zsh_syntax_loaded() { :; }\n",
		},
		{
			directory: "Aloxaf---fzf-tab",
			file:      "fzf-tab.plugin.zsh",
			body:      "function _dotfiles_fzf_tab_loaded() { :; }\n",
		},
		{
			directory: "Freed-Wu---fzf-tab-source",
			file:      "fzf-tab-source.plugin.zsh",
			body:      "zstyle ':fzf-tab:complete:fake:*' fzf-flags loaded\n",
		},
		{
			directory: "zsh-users---zsh-completions",
			file:      "zsh-completions.plugin.zsh",
			body:      "function _dotfiles_zsh_completions_loaded() { :; }\n",
		},
	}

	zinitDirectory := filepath.Join(homeDirectory, ".local", "share", "zinit", "zinit.git")
	if err := os.MkdirAll(zinitDirectory, 0o755); err != nil {
		t.Fatalf("creating fake zinit directory: %v", err)
	}

	fakeZinit := `typeset -gA ZINIT
function zinit() {
    if [[ $1 != light ]]; then
        return 1
    fi
    local plugin_files=("$HOME/.local/share/zinit/plugins/${2//\//---}"/*.plugin.zsh)
    source "${plugin_files[1]}"
}
function zicompinit() { :; }
function zicdreplay() { :; }
`
	zinitScriptPath := filepath.Join(zinitDirectory, "zinit.zsh")
	if err := os.WriteFile(zinitScriptPath, []byte(fakeZinit), 0o644); err != nil {
		t.Fatalf("writing fake zinit: %v", err)
	}

	for _, plugin := range plugins {
		pluginDirectory := filepath.Join(pluginsDirectory, plugin.directory)
		if err := os.MkdirAll(pluginDirectory, 0o755); err != nil {
			t.Fatalf("creating fake plugin directory %s: %v", plugin.directory, err)
		}

		pluginPath := filepath.Join(pluginDirectory, plugin.file)
		if err := os.WriteFile(pluginPath, []byte(plugin.body), 0o644); err != nil {
			t.Fatalf("writing fake plugin %s: %v", plugin.directory, err)
		}
	}

	binDirectory := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(binDirectory, 0o755); err != nil {
		t.Fatalf("creating fake bin directory: %v", err)
	}

	fzfPath := filepath.Join(binDirectory, "fzf")
	fzfScript := `#!/usr/bin/env bash
if [[ "$1" == "--zsh" ]]; then
    cat <<'EOF'
function fzf-completion() { :; }
zle -N fzf-completion
bindkey '^I' fzf-completion
function fzf-tab-complete() { :; }
zle -N fzf-tab-complete
bindkey -M emacs '^I' fzf-tab-complete
EOF
    exit 0
fi
exit 1
`
	if err := os.WriteFile(fzfPath, []byte(fzfScript), 0o755); err != nil {
		t.Fatalf("writing fake fzf binary: %v", err)
	}

	scriptPath := filepath.Join(t.TempDir(), "zinit-noglob-regression.zsh")
	script := `
zmodload zsh/datetime
zmodload zsh/sched

START_TIME=$EPOCHREALTIME
typeset -gA _PROFILE_TIMES
typeset -ga _PERF_TREE _ZSH_ARR

function _write_startup_log() {
    :
}

function _zsplit_colon() {
    _ZSH_ARR=("${(@s.:.)1}")
}

function _require_function() {
    local function_name=$1
    if (( ${+functions[$function_name]} == 0 )); then
        print -r -- "$function_name was not loaded"
        exit 1
    fi
}

function _require_value() {
    local label=$1
    local expected=$2
    local actual=$3

    if [[ "$actual" != "$expected" ]]; then
        print -r -- "$label expected $expected but got $actual"
        exit 1
    fi
}

function _bound_widget() {
    local keymap=$1
    local binding

    binding=$(builtin bindkey -M "$keymap" '^I')
    print -r -- "${binding##* }"
}

setopt noglob no_nomatch
bindkey -v
source "$DOTDOTFILES/zshrc/core/plugins.zsh"

_load_tier1
_require_function _zsh_autosuggest_start

_load_tier2
_require_function _dotfiles_zsh_syntax_loaded
_require_function _dotfiles_fzf_tab_loaded
zstyle -s ':fzf-tab:complete:fake:test' fzf-flags fzf_tab_source_flags
_require_value "fzf-tab-source style" "loaded" "$fzf_tab_source_flags"
_require_value "emacs tab widget" "_dotfiles_tab_complete_or_accept" "$(_bound_widget emacs)"
_require_value "viins tab widget" "_dotfiles_tab_complete_or_accept" "$(_bound_widget viins)"

_load_tier3
_require_function _dotfiles_zsh_completions_loaded

if [[ ! -o noglob ]]; then
    print -r -- "noglob was not restored after local zinit loaders"
    exit 1
fi

print -r -- "zinit deferred loaders work with noglob"
`
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatalf("writing regression script: %v", err)
	}

	cmd := exec.Command("zsh", "-f", scriptPath)
	cmd.Env = append(
		os.Environ(),
		"DOTDOTFILES="+repoRoot,
		"HOME="+homeDirectory,
		"LS_COLORS=",
		"PATH="+binDirectory+string(os.PathListSeparator)+os.Getenv("PATH"),
		"TERM=xterm-256color",
		"XDG_DATA_HOME=",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("running zinit noglob regression script: %v\n%s", err, output)
	}

	if !strings.Contains(string(output), "zinit deferred loaders work with noglob") {
		t.Fatalf("regression script output missing success marker:\n%s", output)
	}
}

func TestTabWidgetPrefersSuggestion(t *testing.T) {
	repoRoot := repositoryRoot(t)
	scriptPath := filepath.Join(t.TempDir(), "tab-widget.zsh")
	script := `
function zle() {
    case $1 in
        autosuggest-accept) BUFFER+=$POSTDISPLAY; POSTDISPLAY= ;;
        fzf-tab-complete) BUFFER=$FAKE_COMPLETION ;;
    esac
}

source "$DOTDOTFILES/zshrc/core/plugins.zsh"
BUFFER=$TYPED_LINE
CURSOR=$((${#BUFFER} - CURSOR_OFFSET))
POSTDISPLAY=$SUGGESTION
_dotfiles_tab_complete_or_accept
print -rn -- "$BUFFER"
`
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatalf("writing tab widget script: %v", err)
	}

	cases := []struct {
		name         string
		typedLine    string
		cursorOffset string
		suggestion   string
		completion   string
		expected     string
	}{
		{
			name:       "completion diverges from suggestion",
			typedLine:  "clyde co",
			suggestion: "nversation export --chat",
			completion: "clyde config/",
			expected:   "clyde conversation export --chat",
		},
		{
			name:       "completion agrees with suggestion",
			typedLine:  "git chec",
			suggestion: "kout main",
			completion: "git checkout ",
			expected:   "git checkout main",
		},
		{
			name:         "cursor before the end of the line",
			typedLine:    "git chec",
			cursorOffset: "4",
			suggestion:   "kout main",
			completion:   "git checkout chec",
			expected:     "git checkout chec",
		},
		{
			name:       "no suggestion",
			typedLine:  "ls con",
			completion: "ls config/",
			expected:   "ls config/",
		},
	}

	for _, testCase := range cases {
		t.Run(
			testCase.name,
			func(t *testing.T) {
				cmd := exec.Command("zsh", "-f", scriptPath)
				cmd.Env = append(
					os.Environ(),
					"DOTDOTFILES="+repoRoot,
					"TYPED_LINE="+testCase.typedLine,
					"CURSOR_OFFSET="+testCase.cursorOffset,
					"SUGGESTION="+testCase.suggestion,
					"FAKE_COMPLETION="+testCase.completion,
				)
				output, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("running tab widget script: %v\n%s", err, output)
				}

				if string(output) != testCase.expected {
					t.Fatalf("line after Tab = %q, expected %q", output, testCase.expected)
				}
			},
		)
	}
}

func TestFzfTabSourceStylesRefreshAfterPluginChange(t *testing.T) {
	repoRoot := repositoryRoot(t)
	homeDirectory := t.TempDir()
	pluginDirectory := filepath.Join(
		homeDirectory,
		".local",
		"share",
		"zinit",
		"plugins",
		"Freed-Wu---fzf-tab-source",
	)
	sourcesDirectory := filepath.Join(pluginDirectory, "sources")

	if err := os.MkdirAll(sourcesDirectory, 0o755); err != nil {
		t.Fatalf("creating fake plugin directory: %v", err)
	}

	pluginPath := filepath.Join(pluginDirectory, "fzf-tab-source.plugin.zsh")
	loadStyle := func(flags string) string {
		t.Helper()

		plugin := "zstyle ':fzf-tab:complete:fake:*' fzf-flags " + flags + "\n"
		if err := os.WriteFile(pluginPath, []byte(plugin), 0o644); err != nil {
			t.Fatalf("writing fake plugin: %v", err)
		}

		past := time.Now().Add(-time.Hour)
		if err := os.Chtimes(pluginPath, past, past); err != nil {
			t.Fatalf("setting fake plugin time: %v", err)
		}

		cmd := exec.Command(
			"zsh",
			"-fc",
			`source "$DOTDOTFILES/zshrc/core/plugins.zsh"
_load_fzf_tab_source
zstyle -s ':fzf-tab:complete:fake:test' fzf-flags flags
print -rn -- "$flags"`,
		)
		cmd.Env = append(os.Environ(), "DOTDOTFILES="+repoRoot, "HOME="+homeDirectory)
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("loading fzf-tab-source styles: %v\n%s", err, output)
		}

		return string(output)
	}

	setSourcesTime := func(modified time.Time) {
		t.Helper()

		if err := os.Chtimes(sourcesDirectory, modified, modified); err != nil {
			t.Fatalf("setting sources time: %v", err)
		}
	}

	setSourcesTime(time.Now().Add(-time.Hour))

	if flags := loadStyle("first"); flags != "first" {
		t.Fatalf("first load = %q, expected first", flags)
	}

	if flags := loadStyle("second"); flags != "first" {
		t.Fatalf("load without a newer plugin = %q, expected the saved first", flags)
	}

	setSourcesTime(time.Now().Add(time.Hour))

	if flags := loadStyle("second"); flags != "second" {
		t.Fatalf("load after a sources change = %q, expected second", flags)
	}
}

func TestGitHubTokenIsReadyForFirstCommand(t *testing.T) {
	repoRoot := repositoryRoot(t)
	binDirectory := t.TempDir()
	// The fake gh prints an inherited token first, as gh does.
	fakeGh := `#!/usr/bin/env bash
printf '%s' "${GH_TOKEN:-$FAKE_KEYRING_TOKEN}"
[[ -n "$FAKE_KEYRING_TOKEN" ]]
`
	if err := os.WriteFile(filepath.Join(binDirectory, "gh"), []byte(fakeGh), 0o755); err != nil {
		t.Fatalf("writing fake gh binary: %v", err)
	}

	// Zsh runs preexec hooks before the second line of a script file.
	loadSecrets := `source "$DOTDOTFILES/zshrc/core/secrets.zsh"; print -r -- "startup=$GH_TOKEN,$GITHUB_TOKEN"
print -r -- "command=$GH_TOKEN,$GITHUB_TOKEN hooks=${#preexec_functions}"
`
	scriptPath := filepath.Join(t.TempDir(), "secrets.zsh")
	if err := os.WriteFile(scriptPath, []byte(loadSecrets), 0o755); err != nil {
		t.Fatalf("writing secrets script: %v", err)
	}

	lookupError := "secrets.zsh: gh auth token failed; GH_TOKEN and GITHUB_TOKEN are unset (run gh auth status)\n"
	cases := []struct {
		name         string
		arguments    []string
		interactive  string
		keyringToken string
		expected     string
	}{
		{
			name:         "interactive shell receives the token before its first command",
			arguments:    []string{"-f", scriptPath},
			interactive:  "1",
			keyringToken: "current",
			expected:     "startup=,\ncommand=current,current hooks=0\n",
		},
		{
			name:         "interactive shell reports a failed lookup",
			arguments:    []string{"-f", scriptPath},
			interactive:  "1",
			keyringToken: "",
			expected:     "startup=,\n" + lookupError + "command=, hooks=0\n",
		},
		{
			name:         "one-command shell loads the token during startup",
			arguments:    []string{"-fc", loadSecrets},
			interactive:  "1",
			keyringToken: "current",
			expected:     "startup=current,current\ncommand=current,current hooks=0\n",
		},
		{
			name:         "agent shell loads the token during startup",
			arguments:    []string{"-f", scriptPath},
			interactive:  "0",
			keyringToken: "current",
			expected:     "startup=current,current\ncommand=current,current hooks=0\n",
		},
		{
			name:         "agent shell clears an inherited token after a failed lookup",
			arguments:    []string{"-f", scriptPath},
			interactive:  "0",
			keyringToken: "",
			expected:     lookupError + "startup=,\ncommand=, hooks=0\n",
		},
	}

	for _, testCase := range cases {
		t.Run(
			testCase.name,
			func(t *testing.T) {
				cmd := exec.Command("zsh", testCase.arguments...)
				cmd.Env = append(
					os.Environ(),
					"DOTDOTFILES="+repoRoot,
					"DOTFILES_INTERACTIVE="+testCase.interactive,
					"FAKE_KEYRING_TOKEN="+testCase.keyringToken,
					"GH_TOKEN=inherited",
					"GITHUB_TOKEN=inherited",
					"HOME="+t.TempDir(),
					"PATH="+binDirectory+string(os.PathListSeparator)+os.Getenv("PATH"),
				)
				output, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("loading secrets: %v\n%s", err, output)
				}

				if string(output) != testCase.expected {
					t.Fatalf("output = %q, expected %q", output, testCase.expected)
				}
			},
		)
	}
}

func TestSitesFoldersAreAvailableBeforeFirstVisit(t *testing.T) {
	repoRoot := repositoryRoot(t)
	homeDirectory := t.TempDir()
	sitesDirectory := filepath.Join(homeDirectory, "Sites")

	for _, name := range []string{"alpha", "alpha-tools", "new project"} {
		if err := os.MkdirAll(filepath.Join(sitesDirectory, name), 0o755); err != nil {
			t.Fatalf("creating Sites folder %s: %v", name, err)
		}
	}

	if err := os.WriteFile(filepath.Join(sitesDirectory, "notes.md"), nil, 0o644); err != nil {
		t.Fatalf("creating Sites file: %v", err)
	}

	// The fake zoxide knows only alpha-tools and returns it for every jump.
	binDirectory := t.TempDir()
	fakeZoxide := `#!/usr/bin/env bash
case "$1" in
    query) printf '%s\n' "$HOME/Sites/alpha-tools" ;;
    *) printf '%s\n' "$@" >&2 ;;
esac
`
	if err := os.WriteFile(
		filepath.Join(binDirectory, "zoxide"),
		[]byte(fakeZoxide),
		0o755,
	); err != nil {
		t.Fatalf("writing fake zoxide binary: %v", err)
	}

	scriptPath := filepath.Join(t.TempDir(), "sites-folders.zsh")
	script := `
source "$DOTDOTFILES/zshrc/core/zsh-shims.zsh"
source "$DOTDOTFILES/zshrc/integrations/zoxide.zsh"
chpwd_functions=()
setopt noglob no_nomatch
builtin cd /
"$@"
print -r -- "folder=$PWD"
print -r -- "suggestion=$suggestion"
`
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatalf("writing Sites folders script: %v", err)
	}

	addedFolders := "add\n--score\n0\n--\n" +
		filepath.Join(sitesDirectory, "alpha") + "\n" +
		filepath.Join(sitesDirectory, "new project") + "\n"

	cases := []struct {
		name     string
		function string
		argument string
		expected string
	}{
		{
			name:     "partial name adds only missing folders",
			function: "__zoxide_z",
			argument: "alph",
			expected: addedFolders + "folder=" + filepath.Join(
				sitesDirectory,
				"alpha-tools",
			) + "\nsuggestion=\n",
		},
		{
			name:     "exact name wins over zoxide ranking",
			function: "__zoxide_z",
			argument: "alpha",
			expected: "folder=" + filepath.Join(sitesDirectory, "alpha") + "\nsuggestion=\n",
		},
		{
			name:     "suggests a bare name",
			function: "_zsh_autosuggest_strategy_sites",
			argument: "cd alpha-",
			expected: "folder=/\nsuggestion=cd alpha-tools\n",
		},
		{
			name:     "suggests a quoted Sites path",
			function: "_zsh_autosuggest_strategy_sites",
			argument: "z ~/Sites/n",
			expected: "folder=/\nsuggestion=z ~/Sites/new\\ project\n",
		},
		{
			name:     "ignores other commands",
			function: "_zsh_autosuggest_strategy_sites",
			argument: "ls alpha",
			expected: "folder=/\nsuggestion=\n",
		},
		{
			name:     "ignores unknown folders",
			function: "_zsh_autosuggest_strategy_sites",
			argument: "cd missing",
			expected: "folder=/\nsuggestion=\n",
		},
	}

	for _, testCase := range cases {
		t.Run(
			testCase.name,
			func(t *testing.T) {
				cmd := exec.Command("zsh", "-f", scriptPath, testCase.function, testCase.argument)
				cmd.Env = append(
					os.Environ(),
					"DOTDOTFILES="+repoRoot,
					"HOME="+homeDirectory,
					"PATH="+binDirectory+string(os.PathListSeparator)+os.Getenv("PATH"),
				)
				output, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("running Sites folders script: %v\n%s", err, output)
				}

				if string(output) != testCase.expected {
					t.Fatalf("output = %q, expected %q", output, testCase.expected)
				}
			},
		)
	}
}

func TestZshenvPreservesInheritedPath(t *testing.T) {
	if _, err := os.Stat("/etc/paths.d"); os.IsNotExist(err) {
		t.Skip("Zsh checks cache freshness against /etc/paths.d.")
	}

	cmd := exec.Command("zsh", "-f", "testdata/path-cache.zsh", t.TempDir())
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("loading the path cache: %v\n%s", err, output)
	}

	const want = "/cached:/usr/bin:/bin:/Rex Server/bin:/tools"
	if !strings.HasSuffix(strings.TrimSpace(string(output)), ":"+want) {
		t.Fatalf("expected PATH to end with %q, got %q", want, output)
	}
}

func TestZshenvDisablesLogBuiltin(t *testing.T) {
	repoRoot := repositoryRoot(t)
	homeDirectory := t.TempDir()
	scriptPath := filepath.Join(t.TempDir(), "zshenv-disable-log.zsh")
	script := `
source "$DOTDOTFILES/home/.zshenv"
kind=$(whence -w log)
if [[ "$kind" == "log: builtin" ]]; then
    print -r -- "log remained a builtin: $kind"
    exit 1
fi
print -r -- "log builtin disabled"
`
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatalf("writing zshenv log script: %v", err)
	}

	cmd := exec.Command("zsh", "-f", scriptPath)
	cmd.Env = append(os.Environ(), "DOTDOTFILES="+repoRoot, "HOME="+homeDirectory, "ZSH_PERF=")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("running zshenv log script: %v\n%s", err, output)
	}

	if !strings.Contains(string(output), "log builtin disabled") {
		t.Fatalf("zshenv log script output missing success marker:\n%s", output)
	}
}

func TestAgentShellGlobMatchesBash(t *testing.T) {
	repoRoot := repositoryRoot(t)
	homeDirectory := t.TempDir()
	workDirectory := t.TempDir()

	for _, name := range []string{"first.txt", "second.txt"} {
		if err := os.WriteFile(filepath.Join(workDirectory, name), nil, 0o644); err != nil {
			t.Fatalf("writing %s: %v", name, err)
		}
	}

	cmd := exec.Command(
		"zsh",
		"-c",
		"print -r -- *.txt 'unmatched:' missing_*.xyz url?key=value[1]",
	)
	cmd.Dir = workDirectory
	cmd.Env = append(
		os.Environ(),
		"CODEX_CI=1",
		"HOME="+homeDirectory,
		"ZDOTDIR="+filepath.Join(repoRoot, "home"),
		"ZSH_PERF=",
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("running agent shell glob command: %v\n%s", err, output)
	}

	expected := "first.txt second.txt unmatched: missing_*.xyz url?key=value[1]\n"
	if string(output) != expected {
		t.Fatalf("agent shell glob output = %q, expected %q", output, expected)
	}
}

func repositoryRoot(t *testing.T) string {
	t.Helper()

	directory, err := os.Getwd()
	if err != nil {
		t.Fatalf("getting working directory: %v", err)
	}

	for {
		pluginsPath := filepath.Join(directory, "zshrc", "core", "plugins.zsh")
		if _, err := os.Stat(pluginsPath); err == nil {
			return directory
		}

		parent := filepath.Dir(directory)
		if parent == directory {
			t.Fatal("repository root with zshrc/core/plugins.zsh was not found")
		}

		directory = parent
	}
}
