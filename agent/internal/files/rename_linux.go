//go:build linux

package files

import "golang.org/x/sys/unix"

// renameNoReplace renames from to to inside the folder open as dir, and
// fails with EEXIST when to exists, even one made a moment before.
func renameNoReplace(dir int, from, to string) error {
	return unix.Renameat2(dir, from, dir, to, unix.RENAME_NOREPLACE)
}
