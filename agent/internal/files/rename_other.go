//go:build !linux

package files

import (
	"errors"

	"golang.org/x/sys/unix"
)

// renameNoReplace renames from to to inside the folder open as dir, and
// fails with EEXIST when to exists. Only Linux does both at once; the
// agent runs there, this is for development.
func renameNoReplace(dir int, from, to string) error {
	var stat unix.Stat_t

	switch err := unix.Fstatat(dir, to, &stat, unix.AT_SYMLINK_NOFOLLOW); {
	case err == nil:
		return unix.EEXIST
	case !errors.Is(err, unix.ENOENT):
		return err
	}

	return unix.Renameat(dir, from, dir, to)
}
