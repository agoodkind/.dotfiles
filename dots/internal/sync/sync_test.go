package sync

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"goodkind.io/.dotfiles/internal/sync/platform"
	"goodkind.io/.dotfiles/internal/telemetry"
)

func TestRunExitsWhenSyncLockIsHeld(t *testing.T) {
	homeDirectory := t.TempDir()
	dotfilesDirectory := filepath.Join(homeDirectory, ".dotfiles")
	logPath := filepath.Join(homeDirectory, ".cache", "dotfiles", "sync.log")
	lockPath := filepath.Join(homeDirectory, ".cache", "dotfiles_sync.flock")

	t.Setenv("HOME", homeDirectory)
	t.Setenv("DOTDOTFILES", dotfilesDirectory)
	t.Setenv("DOTFILES_LOG", logPath)

	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatalf("creating lock directory: %v", err)
	}

	lockFile, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o666)
	if err != nil {
		t.Fatalf("opening lock file: %v", err)
	}
	defer lockFile.Close()

	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatalf("holding sync lock: %v", err)
	}

	err = Run(
		t.Context(),
		Options{
			Mode:           Quick,
			SkipGit:        true,
			SkipNetwork:    true,
			SkipCursorSync: true,
			UseDefaults:    true,
		},
	)
	if !errors.Is(err, ErrSyncAlreadyRunning) {
		t.Fatalf("Run returned %v, want ErrSyncAlreadyRunning", err)
	}

	err = RunScheduled(
		t.Context(),
		func(context.Context) (Mode, string, error) {
			t.Fatal("scheduler attempted an update before acquiring the lock")

			return Extensive, "new", nil
		},
	)
	if !errors.Is(err, ErrSyncAlreadyRunning) {
		t.Fatalf("scheduled sync returned %v while busy", err)
	}

	logBytes, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("reading sync log: %v", err)
	}

	logContent := string(logBytes)
	if !strings.Contains(logContent, "Another sync is running. This sync did not run.") {
		t.Fatalf("sync log did not contain lock skip message:\n%s", logContent)
	}

	if strings.Contains(logContent, "Dotfiles sync started") {
		t.Fatalf("sync log entered main sync pipeline while lock was held:\n%s", logContent)
	}

	notificationPath := filepath.Join(homeDirectory, ".cache", "dotfiles", "notifications")
	if _, err := os.Stat(notificationPath); !os.IsNotExist(err) {
		t.Fatalf("notification file exists after lock skip: %v", err)
	}

	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatalf("releasing sync lock: %v", err)
	}

	if err := Run(t.Context(), Options{DryRun: true}); err != nil {
		t.Fatalf("sync after lock release: %v", err)
	}
}

func TestSyncModesChooseMaintenance(t *testing.T) {
	for _, test := range []struct {
		mode Mode
		want []string
	}{
		{Quick, []string{"Maintaining Zinit"}},
		{Standard, []string{"Running OS setup", "Maintaining Zinit", "Installing custom tools"}},
		{
			Extensive,
			[]string{
				"Running OS setup",
				"Maintaining Zinit",
				"Installing custom tools",
				"Updating Neovim plugins",
				"Cleaning up Homebrew",
			},
		},
	} {
		var steps []string
		err := runUpdateSteps(
			Options{Mode: test.mode},
			"",
			nil,
			func(name string, _ bool, _ func(context.Context) error) error {
				steps = append(steps, name)

				return nil
			},
		)
		if err != nil || !slices.Equal(steps, test.want) {
			t.Fatalf("mode %d ran %v, want %v, error %v", test.mode, steps, test.want, err)
		}
	}
}

func TestSyncRecordsAppliedRevisionAndWeeklyMaintenance(t *testing.T) {
	t.Setenv("DOTFILES_CONFIG_DIR", filepath.Join("..", "..", "..", "config"))
	t.Setenv("HOME", t.TempDir())
	dir := newSyncTestRepo(t)
	head, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}

	revision := strings.TrimSpace(string(head))
	logger, err := telemetry.NewLogger(filepath.Join(dir, "test.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer logger.Close()

	failure := errors.New("plugin update failed")

	packages := errors.Join(platform.PackageErrors{errors.New("upgrade failed")})
	for _, test := range []struct {
		name       string
		options    Options
		stepErr    error
		wantRecord bool
		wantSteps  int
	}{
		{"quick", Options{Mode: Quick}, nil, false, 2},
		{"failed quick", Options{Mode: Quick}, failure, false, 2},
		{"standard", Options{}, nil, false, 2},
		{"offline", Options{Mode: Extensive, SkipNetwork: true}, nil, false, 2},
		{"dry", Options{Mode: Extensive, DryRun: true}, nil, false, 0},
		{"failed", Options{Mode: Extensive}, failure, false, 2},
		{"package failed", Options{Mode: Extensive}, packages, true, 2},
		{"mixed failures", Options{Mode: Extensive}, errors.Join(packages, failure), false, 2},
		{"cancelled", Options{Mode: Extensive}, errors.Join(packages, context.Canceled), false, 2},
		{"strict", Options{Mode: Extensive, StrictMode: true}, failure, false, 1},
		{"success", Options{Mode: Extensive}, nil, true, 2},
	} {
		t.Run(
			test.name,
			func(t *testing.T) {
				ran := 0
				steps := func(_ Options, _ string, _ *telemetry.Logger, step syncStep) error {
					if err := step(
						"plugins",
						false,
						func(context.Context) error {
							ran++

							return test.stepErr
						},
					); err != nil {
						return err
					}

					return step(
						"independent task",
						false,
						func(context.Context) error {
							ran++

							return nil
						},
					)
				}
				t.Setenv("XDG_CACHE_HOME", t.TempDir())
				if err := writeMarker(revisionMarker(), "previous"); err != nil {
					t.Fatal(err)
				}

				marker, err := weeklyMarker(dir)
				if err != nil {
					t.Fatal(err)
				}

				err = execute(t.Context(), test.options, dir, logger, steps, revision)
				if !errors.Is(err, test.stepErr) || ran != test.wantSteps {
					t.Fatalf("ran %d steps, got %v", ran, err)
				}

				pending, readErr := NeedsSync(revision)
				wantRetry := test.stepErr != nil || test.options.DryRun || test.options.SkipNetwork
				if readErr != nil || pending != wantRetry {
					t.Fatalf("retry = %v, want %v, error %v", pending, wantRetry, readErr)
				}

				if previousPending, err := NeedsSync("previous"); err != nil ||
					previousPending == wantRetry {
					t.Fatalf("previous revision pending = %v, error %v", previousPending, err)
				}

				_, statErr := os.Stat(marker)
				if test.wantRecord && statErr != nil || !test.wantRecord && !os.IsNotExist(
					statErr,
				) {
					t.Fatalf(
						"expected weekly completion %v, stat error %v",
						test.wantRecord,
						statErr,
					)
				}
			},
		)
	}
}
