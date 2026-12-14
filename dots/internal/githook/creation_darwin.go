package githook

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"golang.org/x/sys/unix"
)

func creationTime(ctx context.Context, path string) (time.Time, error) {
	var status unix.Stat_t
	if err := unix.Lstat(path, &status); err != nil {
		slog.WarnContext(ctx, "cannot read a folder creation time", "path", path, "err", err)

		return time.Time{}, fmt.Errorf("read the creation time of %s: %w", path, err)
	}

	return time.Unix(status.Btim.Unix()), nil
}
