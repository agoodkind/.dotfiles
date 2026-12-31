package repository

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"goodkind.io/.dotfiles/internal/telemetry"
	"goodkind.io/.dotfiles/internal/util"
	"goodkind.io/.dotfiles/internal/version"
	"goodkind.io/go-makefile/selfupdate"
)

// ErrReleasePending means GitHub has not released this checkout yet.
var ErrReleasePending = errors.New("wait for a dots release that includes the local commits")

var errDevelopmentBuild = errors.New(
	"dots cannot replace a development build during sync. Run ./install.sh --switch-to-release to switch intentionally",
)

type installBinaries func(
	context.Context,
	selfupdate.InstallReleaseBinariesOptions,
) ([]selfupdate.InstallReleaseBinaryResult, error)

var rollingTag = regexp.MustCompile("^[0-9]{12}-[0-9a-f]+-[0-9a-f]+$")

func updateRelease(
	ctx context.Context,
	repo *git.Repository,
	logger *telemetry.Logger,
	head *plumbing.Reference,
	install installBinaries,
) error {
	remote, err := repo.Remote("origin")
	if err != nil {
		slog.WarnContext(ctx, "opening the dotfiles remote", "err", err)

		return fmt.Errorf("open dotfiles origin: %w", err)
	}

	refs, err := remote.ListContext(ctx, &git.ListOptions{})
	if err != nil {
		return fmt.Errorf("list remote dotfiles references: %w", err)
	}

	current, err := repo.CommitObject(head.Hash())
	if err != nil {
		return fmt.Errorf("read local commit: %w", err)
	}

	tip, err := fetchMain(ctx, repo, remote, refs)
	if err != nil {
		return err
	}

	if err := checkHistory(ctx, logger, current, tip); err != nil {
		return err
	}

	tag, target, err := latestRelease(refs, current, tip)
	if err != nil {
		return err
	}

	if version.Version == tag && strings.HasPrefix(target.Hash.String(), version.Commit) {
		return fastForward(ctx, repo, current, target)
	}

	return installRelease(ctx, logger, repo, current, target, tag, install)
}

// Publishing a tag does not require another pack of Git objects.
func fetchMain(
	ctx context.Context,
	repo *git.Repository,
	remote *git.Remote,
	refs []*plumbing.Reference,
) (*object.Commit, error) {
	var tip plumbing.Hash

	for _, ref := range refs {
		if ref.Name() == plumbing.NewBranchReferenceName("main") {
			tip = ref.Hash()

			break
		}
	}

	if tip.IsZero() {
		return nil, fmt.Errorf("find main on origin: %w", plumbing.ErrReferenceNotFound)
	}

	local, err := repo.Reference(plumbing.NewRemoteReferenceName("origin", "main"), true)
	if err != nil && !errors.Is(err, plumbing.ErrReferenceNotFound) {
		return nil, fmt.Errorf("read origin/main: %w", err)
	}

	if local == nil || local.Hash() != tip {
		var options git.FetchOptions
		options.Prune = true
		options.Tags = git.AllTags
		if err := remote.FetchContext(ctx, &options); err != nil &&
			!errors.Is(err, git.NoErrAlreadyUpToDate) {
			slog.WarnContext(ctx, "fetching dotfiles", "err", err)

			return nil, fmt.Errorf("fetch dotfiles: %w", err)
		}
	}

	commit, err := repo.CommitObject(tip)
	if err != nil {
		return nil, fmt.Errorf("read origin/main commit: %w", err)
	}

	return commit, nil
}

func latestRelease(
	refs []*plumbing.Reference,
	current *object.Commit,
	tip *object.Commit,
) (string, *object.Commit, error) {
	releases := make(map[plumbing.Hash]string)

	for _, ref := range refs {
		if !ref.Name().IsTag() {
			continue
		}

		tag := ref.Name().Short()
		if rollingTag.MatchString(tag) && tag > releases[ref.Hash()] {
			releases[ref.Hash()] = tag
		}
	}

	for {
		if tag, ok := releases[tip.Hash]; ok {
			return tag, tip, nil
		}

		if tip.Hash == current.Hash || tip.NumParents() == 0 {
			return "", nil, ErrReleasePending
		}

		parent, err := tip.Parent(0)
		if err != nil {
			slog.Warn("reading dotfiles release history", "err", err)

			return "", nil, fmt.Errorf("read release history: %w", err)
		}

		tip = parent
	}
}

func installRelease(
	ctx context.Context,
	logger *telemetry.Logger,
	repo *git.Repository,
	current *object.Commit,
	target *object.Commit,
	tag string,
	install installBinaries,
) error {
	if !rollingTag.MatchString(version.Version) {
		return errDevelopmentBuild
	}

	binary, err := util.DotsBinaryPath(ctx)
	if err != nil {
		return fmt.Errorf("locate the dots installation: %w", err)
	}

	// Stage beside the installed binary. A rejected merge must leave it intact.
	stage, err := os.MkdirTemp(filepath.Dir(binary), ".dots-release-*")
	if err != nil {
		slog.WarnContext(ctx, "creating the release directory", "err", err)

		return fmt.Errorf("stage dots release %s: %w", tag, err)
	}
	defer os.RemoveAll(stage)

	var option selfupdate.Options
	option.Config.Repo = "agoodkind/.dotfiles"
	option.Config.Binary = "dots"
	option.Config.DarwinImage = option.Config.Binary
	option.Config.ValidateArgs = []string{"version"}
	option.Config.ValidateMatch = "dots " + tag
	option.ExpectedCommit = target.Hash.String()

	var request selfupdate.InstallReleaseBinariesOptions
	request.Options = []selfupdate.Options{option}
	request.Channel = selfupdate.ReleaseChannelRolling
	request.BinDir = stage
	logger.InfoContext(ctx, "Verifying dots release "+tag)
	if _, err := install(ctx, request); err != nil {
		slog.WarnContext(ctx, "verifying the dots release", "tag", tag, "err", err)

		return fmt.Errorf("verify dots release %s: %w", tag, err)
	}

	if err := fastForward(ctx, repo, current, target); err != nil {
		return err
	}

	if err := os.Rename(filepath.Join(stage, "dots"), binary); err != nil {
		slog.WarnContext(ctx, "installing the dots release", "tag", tag, "err", err)

		return fmt.Errorf("install dots release %s: %w", tag, err)
	}

	return nil
}
