package updater

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	syncer "goodkind.io/.dotfiles/internal/sync"
)

func TestWeeklyMaintenanceTakesPriority(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "zinit.zsh"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if mode, run := selectMode(true, true, dir); !run || mode != syncer.Extensive {
		t.Fatal("new commits must not delay weekly maintenance")
	}

	if mode, run := selectMode(true, false, dir); !run || mode != syncer.Quick {
		t.Fatal("a repository update alone should trigger quick sync")
	}

	if _, run := selectMode(false, false, dir); run {
		t.Fatal("dispatch repeated sync without changes")
	}
}

func TestWeeklyDeadline(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "weekly_update")
	synctest.Test(
		t,
		func(t *testing.T) {
			check := func(want bool) {
				t.Helper()
				due, err := needsWeeklyUpdate(marker, 168)
				if err != nil || due != want {
					t.Fatalf("weekly maintenance due = %v, want %v, error %v", due, want, err)
				}
			}
			check(true)

			for _, value := range []string{
				"invalid",
				strconv.FormatInt(time.Now().Add(24*time.Hour).Unix(), 10),
				strconv.FormatInt(time.Now().Add(-168*time.Hour).Unix(), 10),
			} {
				if err := os.WriteFile(marker, []byte(value), 0o600); err != nil {
					t.Fatal(err)
				}

				check(true)
			}

			if err := os.WriteFile(
				marker,
				[]byte(strconv.FormatInt(time.Now().Unix(), 10)),
				0o600,
			); err != nil {
				t.Fatal(err)
			}

			check(false)
		},
	)
}
