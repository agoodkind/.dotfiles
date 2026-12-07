package githook

import (
	"os"
	"path/filepath"
	"strings"
)

const claudeFolder = ".claude"

func claudeFolderInRepository(path string) bool {
	segments := strings.Split(filepath.Clean(path), string(filepath.Separator))
	for index, segment := range segments {
		if segment != claudeFolder {
			continue
		}

		parent := strings.Join(segments[:index], string(filepath.Separator))
		if parent == "" {
			parent = string(filepath.Separator)
		}

		if insideRepository(parent) {
			return true
		}
	}

	return false
}

func insideRepository(dir string) bool {
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return true
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}

		dir = parent
	}
}
