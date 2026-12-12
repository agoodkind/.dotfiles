package syncer

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"goodkind.io/.dotfiles/internal/sync/compilation"
	"goodkind.io/.dotfiles/internal/sync/corpus"
)

// Upload renders the dotfiles corpus and updates Cursor user rules.
//
// Only an explicit Cursor sync requests an upload.
//
// Example:
//
//	if err := syncer.Upload(); err != nil {
//		return err
//	}
func Upload() error {
	dotfiles := os.Getenv("DOTDOTFILES")
	if dotfiles == "" {
		dotfiles = filepath.Join(os.Getenv("HOME"), ".dotfiles")
	}

	sourceSet, err := corpus.LoadSourceSet(dotfiles)
	if err != nil {
		slog.Error("loading corpus for cursor upload", "err", err)

		return fmt.Errorf("loading corpus for cursor upload: %w", err)
	}

	style := compilation.RuleRenderStyle{SkillsRelDir: "../skills", Harness: "cursor"}
	rules, err := compilation.RenderRulesForUploadFromSourceSet(sourceSet, style)
	if err != nil {
		return fmt.Errorf("rendering corpus rules for cursor upload: %w", err)
	}

	return Run(rules)
}
