package githook

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"golang.org/x/sys/unix"
)

var errCreationTimeMissing = errors.New("the file system does not record creation times")

func creationTime(ctx context.Context, path string) (time.Time, error) {
	var status unix.Statx_t
	if err := unix.Statx(
		unix.AT_FDCWD,
		path,
		unix.AT_SYMLINK_NOFOLLOW,
		unix.STATX_BTIME,
		&status,
	); err != nil {
		slog.WarnContext(ctx, "cannot read a folder creation time", "path", path, "err", err)

		return time.Time{}, fmt.Errorf("read the creation time of %s: %w", path, err)
	}

	if status.Mask&unix.STATX_BTIME == 0 {
		slog.WarnContext(ctx, "cannot read a folder creation time", "path", path)

		return time.Time{}, fmt.Errorf("%w: %s", errCreationTimeMissing, path)
	}

	return time.Unix(status.Btime.Sec, int64(status.Btime.Nsec)), nil
}
