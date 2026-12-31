// Package homebrew upgrades outdated packages individually.
package homebrew

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"goodkind.io/.dotfiles/internal/telemetry"
)

// Runner separates the package list on stdout from diagnostics on stderr.
type Runner interface {
	Capture(ctx context.Context, command string, args ...string) (string, string, error)
}

// Options controls package upgrades during an extensive sync.
type Options struct {
	Casks   bool
	Strict  bool
	Log     *telemetry.Logger
	LogPath string
}

type outdatedPackage struct {
	Name   string `json:"name"`
	Pinned bool   `json:"pinned"`
}

type outdatedPackages struct {
	Formulae []outdatedPackage `json:"formulae"`
	Casks    []outdatedPackage `json:"casks"`
}

const (
	notificationDiagnosticLimit = 600
	diagnosticLines             = 3
)

var errInvalidList = errors.New("expected formulae and casks arrays with package names")

// Upgrade runs one unattended upgrade for each outdated, unpinned package.
//
// The slice lists failed packages. A separate error indicates that the
// listing failed, strict mode stopped the run, or the context was canceled.
//
// Example result:
//
//	[upgrade example: exit status 1], nil
func Upgrade(ctx context.Context, runner Runner, opts Options) ([]error, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("start upgrades: %w", err)
	}

	output, diagnostic, err := runner.Capture(ctx, "brew", "outdated", "--json=v2", "--greedy")
	if opts.Log != nil {
		opts.Log.RawOutputContext(ctx, diagnostic)
	}

	if err != nil {
		slog.WarnContext(ctx, "listing outdated packages", "err", err)

		return nil, fmt.Errorf("list outdated packages: %w", errors.Join(err, ctx.Err()))
	}

	var packages outdatedPackages
	if err := json.Unmarshal([]byte(output), &packages); err != nil {
		slog.WarnContext(ctx, "decoding outdated packages", "err", err)

		return nil, fmt.Errorf("read outdated packages: %w", err)
	}

	if packages.Formulae == nil || packages.Casks == nil {
		return nil, errInvalidList
	}

	if !opts.Casks {
		packages.Casks = nil
	}

	return opts.upgradePackages(ctx, runner, packages)
}

func (opts Options) upgradePackages(
	ctx context.Context,
	runner Runner,
	packages outdatedPackages,
) ([]error, error) {
	var failures []error

	for _, group := range []struct {
		items []outdatedPackage
		flags []string
	}{
		{packages.Formulae, []string{"--formula"}},
		{packages.Casks, []string{"--cask", "--greedy"}},
	} {
		for _, item := range group.items {
			if err := ctx.Err(); err != nil {
				return failures, fmt.Errorf("start package upgrade: %w", err)
			}

			if item.Pinned {
				continue
			}

			if strings.TrimSpace(item.Name) == "" || strings.HasPrefix(item.Name, "-") {
				return failures, errInvalidList
			}

			args := append([]string{"upgrade", "--no-ask"}, group.flags...)
			stdout, stderr, err := runner.Capture(ctx, "brew", append(args, item.Name)...)
			if opts.Log != nil {
				opts.Log.RawOutputContext(ctx, stdout)
				opts.Log.RawOutputContext(ctx, stderr)
			}

			if ctx.Err() != nil {
				return failures, fmt.Errorf("upgrade %s: %w", item.Name, ctx.Err())
			}

			if err != nil {
				slog.WarnContext(
					ctx,
					"upgrading Homebrew package",
					"package",
					item.Name,
					"err",
					err,
				)
				opts.report(ctx, item.Name, stdout+"\n"+stderr, err)
				failure := fmt.Errorf("upgrade %s: %w", item.Name, err)
				if opts.Strict {
					return failures, failure
				}

				failures = append(failures, failure)
			}
		}
	}

	return failures, nil
}

func (opts Options) report(ctx context.Context, name, diagnostic string, err error) {
	message := "Homebrew package " + name + " failed: " + err.Error()
	if strings.TrimSpace(diagnostic) != "" {
		message += ": " + failureDiagnostic(diagnostic)
	}

	if opts.Log != nil {
		if notifyErr := telemetry.Notify(
			"error",
			message,
			opts.LogPath,
			telemetry.RunID(ctx),
		); notifyErr != nil {
			opts.Log.WarnContextWithErr(ctx, "notification write failed", notifyErr)
		}
	}
}

func failureDiagnostic(output string) string {
	lines := strings.Split(output, "\n")
	selected := make([]string, 0, diagnosticLines)
	lastLine := ""

	for _, line := range lines {
		line = strings.Join(strings.Fields(line), " ")
		if line == "" {
			continue
		}

		lastLine = line
		lower := strings.ToLower(line)
		if len(selected) == 0 && !strings.Contains(lower, "error:") &&
			!strings.Contains(lower, "exception") &&
			!strings.Contains(lower, "failed") {
			continue
		}

		selected = append(selected, line)
		if len(selected) == diagnosticLines {
			break
		}
	}

	diagnostic := lastLine
	if len(selected) > 0 {
		diagnostic = strings.Join(selected, " ")
	}

	characters := []rune(diagnostic)
	if len(characters) > notificationDiagnosticLimit {
		diagnostic = string(characters[:notificationDiagnosticLimit]) + " (full diagnostic in log)"
	}

	return diagnostic
}
