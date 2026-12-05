package freshsmoke

import (
	"slices"
	"testing"
)

func TestInstallArgsIncludesSkipGitBeforeExtraArgs(t *testing.T) {
	got := installArgs("/repo/install.sh", "--strict")
	want := []string{"/repo/install.sh", "--use-defaults", "--skip-git", "--strict"}
	if !slices.Equal(got, want) {
		t.Fatalf("installArgs() = %#v, want %#v", got, want)
	}
}
